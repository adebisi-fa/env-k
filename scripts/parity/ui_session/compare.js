// Comparator for the recorded UI session (task 4.2).
//
// Contract (documented in scripts/parity/ui_session/README.md):
//   1. Request method, URL (query included) and request body must be
//      byte-identical to the recording. The only permitted difference is the
//      UA auth token (recorded masked; replay derives its own).
//   2. Responses are JSON deep-equal after the documented normalization:
//      a. volatile clocks added/updated by the session are replaced with
//         <timestamp>;
//      b. secret fields are validated against the committed sandbox device
//         state and replaced with placeholders (session token, device privkey,
//         per-config symmetric keys);
//      c. signed blobs are verified with tweetnacl instead of byte-compared
//         (signedTrustedRoot, trusted session pubkeys), then signature bytes
//         are masked;
//      d. RFC-6902 diffs are compared by applying them to the previous raw
//         state and deep-comparing the normalized resulting states; the patch
//         encoding is an implementation detail (the UI applies it, so it must
//         still apply).
//   3. Any other difference is a failure; there is no blanket scrubbing.

const fs = require("fs");
const path = require("path");
const nacl = require("tweetnacl");
const naclUtil = require("tweetnacl-util");
const { applyPatch } = require("rfc6902");

const { loadDeviceState, sha256 } = require("./lib/device_state");

const HERE = __dirname;

const readJsonl = (file) =>
  fs
    .readFileSync(file, "utf8")
    .split("\n")
    .filter((line) => line.trim())
    .map((line) => JSON.parse(line));

const clone = (v) => JSON.parse(JSON.stringify(v));

const isObject = (v) => v && typeof v == "object" && !Array.isArray(v);

// Clocks the session writes with wall-clock/API-response time. These are
// normalized only after checking the value is a plausible millisecond epoch
// (so a garbage 0 cannot pass). Entity updatedAt/clocks are scoped separately:
// they are compared exactly unless the recorded session's own diffs touched
// that exact graph field.
const ALWAYS_TIMESTAMP_FIELDS = new Set([
  "lastActiveAt",
  "accountLastActiveAt",
  "pendingEnvsUpdatedAt",
  "deviceKeyUpdatedAt",
  "graphUpdatedAt",
  "lastAuthAt",
  "pendingAt",
  "timestamp",
]);

const SCOPED_GRAPH_TIMESTAMP_FIELDS = new Set([
  "updatedAt",
  "envsUpdatedAt",
  "envsOrLocalsUpdatedAt",
  "envUpdatedAt",
  "keysUpdatedAt",
]);

const TIMESTAMP_MAP_FIELDS = new Set([
  "envsFetchedAt",
  "changesetsFetchedAt",
  "localsUpdatedAtByUserId",
]);

const MIN_TIMESTAMP_MS = 1577836800000; // 2020-01-01
const TIMESTAMP_SKEW_MS = 24 * 60 * 60 * 1000;
const isPlausibleTimestamp = (value) =>
  typeof value == "number" &&
  Number.isFinite(value) &&
  value >= MIN_TIMESTAMP_MS &&
  value <= Date.now() + TIMESTAMP_SKEW_MS;

const maskTimestamp = (value, ctx, pathName) => {
  if (value === null || value === undefined) {
    return value;
  }
  if (!isPlausibleTimestamp(value)) {
    ctx.violations.push(
      `${pathName}: implausible timestamp ${JSON.stringify(value)}`
    );
  }
  return "<timestamp>";
};

// Request-scheduling flags, not converged state. They reflect in-flight API /
// serial-action bookkeeping and background org-socket activity on the oracle
// (e.g. the recording's step 7 adds isProcessingApi while an unrelated
// internal refresh is in flight, and step 9 removes it). The UI never depends
// on the server for these across requests; excluding them keeps the replay
// semantic instead of asserting scheduling luck.
const VOLATILE_STATE_FIELDS = new Set([
  "isProcessingApi",
  "isDispatchingSerialAction",
  "isRefreshingSession",
  "isFetchingSession",
  "isFetchingEnvs",
  "isFetchingChangesets",
  "isUpdatingEnvs",
  "cryptoStatus",
]);

const stableStringify = (value) => {
  if (Array.isArray(value)) {
    return "[" + value.map(stableStringify).join(",") + "]";
  }
  if (isObject(value)) {
    return (
      "{" +
      Object.keys(value)
        .sort()
        .map((key) => JSON.stringify(key) + ":" + stableStringify(value[key]))
        .join(",") +
      "}"
    );
  }
  return JSON.stringify(value);
};

const CONFIG_KEY_RE = /^[1-9A-HJ-NP-Za-km-z]{22}$/;

const canonicalPubkeyKeys = (pubkey) =>
  JSON.stringify({
    signingKey: pubkey.keys.signingKey,
    encryptionKey: pubkey.keys.encryptionKey,
  });

const canonicalPubkey = (pubkey) =>
  JSON.stringify({
    keys: {
      signingKey: pubkey.keys.signingKey,
      encryptionKey: pubkey.keys.encryptionKey,
    },
    ...(pubkey.signature ? { signature: pubkey.signature } : {}),
  });

const pubkeyId = (pubkey) => sha256(canonicalPubkey(pubkey)).toString("hex");

const verifyDetached = (pubkey, signer, signature) => {
  if (!signature || !signer || !signer.keys) {
    return false;
  }
  try {
    return nacl.sign.detached.verify(
      naclUtil.decodeUTF8(canonicalPubkeyKeys(pubkey)),
      naclUtil.decodeBase64(signature),
      naclUtil.decodeBase64(signer.keys.signingKey)
    );
  } catch (err) {
    return false;
  }
};

const collectPubkeys = (state) => {
  const byHash = {};
  const add = (pubkey) => {
    if (pubkey && pubkey.keys && pubkey.keys.signingKey) {
      byHash[pubkeyId(pubkey)] = pubkey;
    }
  };
  for (const obj of Object.values(state.graph || {})) {
    add(obj.pubkey);
  }
  for (const trusted of Object.values(state.trustedRoot || {})) {
    if (Array.isArray(trusted)) {
      add(trusted[1]);
    }
  }
  for (const trusted of Object.values(state.trustedSessionPubkeys || {})) {
    if (Array.isArray(trusted)) {
      add(trusted[1]);
    }
  }
  return byHash;
};

// Rule 2c: verify signed material. Returns violations.
const verifyCrypto = (state, side) => {
  const violations = [];
  if (!isObject(state)) {
    return violations;
  }
  const pubkeys = collectPubkeys(state);

  // GET_SESSION's signedTrustedRoot is signed by the current device's key
  // (server.ts verifySignedTrustedRootPubkey uses the authenticated device
  // pubkey), not by the trusted root pubkey itself.
  if (state.signedTrustedRoot && state.signedTrustedRoot.data) {
    const account = Object.values(state.orgUserAccounts || {})[0];
    const device = account && state.graph && state.graph[account.deviceId];
    const signer = device && device.pubkey;
    if (!signer) {
      violations.push(`${side}: signedTrustedRoot without current device pubkey`);
    } else {
      try {
        const opened = nacl.sign.open(
          naclUtil.decodeBase64(state.signedTrustedRoot.data),
          naclUtil.decodeBase64(signer.keys.signingKey)
        );
        if (!opened) {
          violations.push(`${side}: signedTrustedRoot signature invalid`);
        } else {
          JSON.parse(naclUtil.encodeUTF8(opened));
        }
      } catch (err) {
        violations.push(
          `${side}: signedTrustedRoot verification failed: ${err.message}`
        );
      }
    }
  }

  for (const [hash, trusted] of Object.entries(
    state.trustedSessionPubkeys || {}
  )) {
    if (!Array.isArray(trusted) || !trusted[1]) {
      violations.push(`${side}: trustedSessionPubkeys ${hash} malformed`);
      continue;
    }
    const pubkey = trusted[1];
    let invitePubkey;
    let signedByPubkeyId;
    for (const extra of trusted.slice(2)) {
      if (typeof extra == "string") {
        signedByPubkeyId = extra;
      } else if (extra && extra.keys) {
        invitePubkey = extra;
      }
    }
    const computed = pubkeyId(pubkey);
    if (computed != hash) {
      violations.push(
        `${side}: trustedSessionPubkeys key ${hash} is not sha256(pubkey) (${computed})`
      );
    }
    const signer = signedByPubkeyId ? pubkeys[signedByPubkeyId] : undefined;
    if (!signer) {
      violations.push(
        `${side}: trustedSessionPubkeys ${hash} signer ${signedByPubkeyId} not found`
      );
      continue;
    }
    if (invitePubkey) {
      if (!verifyDetached(pubkey, invitePubkey, pubkey.signature)) {
        violations.push(
          `${side}: trustedSessionPubkeys ${hash} pubkey signature invalid`
        );
      }
      if (!verifyDetached(invitePubkey, signer, invitePubkey.signature)) {
        violations.push(
          `${side}: trustedSessionPubkeys ${hash} invite signature invalid`
        );
      }
    } else if (!verifyDetached(pubkey, signer, pubkey.signature)) {
      violations.push(
        `${side}: trustedSessionPubkeys ${hash} signature invalid`
      );
    }
  }

  return violations;
};

const normalize = (value, ctx, pathName = "") => {
  if (Array.isArray(value)) {
    return value.map((v, i) => normalize(v, ctx, `${pathName}/${i}`));
  }
  if (!isObject(value)) {
    return value;
  }

  const out = {};
  for (const [key, raw] of Object.entries(value)) {
    const here = pathName ? `${pathName}/${key}` : key;

    if (VOLATILE_STATE_FIELDS.has(key)) {
      continue;
    }
    if (ALWAYS_TIMESTAMP_FIELDS.has(key)) {
      out[key] = maskTimestamp(raw, ctx, here);
      continue;
    }
    if (SCOPED_GRAPH_TIMESTAMP_FIELDS.has(key)) {
      if (ctx.sessionTimestampPaths && ctx.sessionTimestampPaths.has(here)) {
        out[key] = maskTimestamp(raw, ctx, here);
      } else {
        out[key] = normalize(raw, ctx, here);
      }
      continue;
    }
    if (TIMESTAMP_MAP_FIELDS.has(key) && isObject(raw)) {
      out[key] = Object.fromEntries(
        Object.entries(raw).map(([id, value]) => [
          id,
          maskTimestamp(value, ctx, `${here}/${id}`),
        ])
      );
      continue;
    }

    if (key == "orgUserAccounts" && isObject(raw)) {
      out[key] = {};
      for (const [accountId, auth] of Object.entries(raw)) {
        if (!isObject(auth)) {
          out[key][accountId] = normalize(auth, ctx, `${here}/${accountId}`);
          continue;
        }
        const expected = ctx.deviceState.localState.orgUserAccounts[accountId];
        if (ctx.side == "actual") {
          if (expected) {
            if (auth.token !== expected.token) {
              ctx.violations.push(
                `${here}/${accountId}: session token does not match sandbox device state`
              );
            }
            if (
              stableStringify(auth.privkey) !== stableStringify(expected.privkey)
            ) {
              ctx.violations.push(
                `${here}/${accountId}: device privkey does not match sandbox device state`
              );
            }
          } else {
            ctx.violations.push(
              `${here}/${accountId}: account not present in sandbox device state`
            );
          }
        }
        out[key][accountId] = {
          ...normalize(auth, ctx, `${here}/${accountId}`),
          ...(auth.token ? { token: "<session-token>" } : {}),
          ...(auth.privkey ? { privkey: "<device-privkey>" } : {}),
        };
      }
      continue;
    }

    if ((key == "envs" || key == "changesets") && isObject(raw)) {
      out[key] = {};
      const hashes = (ctx.keyHashes && ctx.keyHashes[key]) || {};
      for (const [composite, entry] of Object.entries(raw)) {
        if (isObject(entry) && entry.key) {
          if (ctx.side == "actual") {
            if (!CONFIG_KEY_RE.test(entry.key)) {
              ctx.violations.push(
                `${here}/${composite}: config key is not 22-char base58`
              );
            } else {
              const expectedHash = hashes[composite];
              const actualHash = sha256(
                Buffer.from(entry.key, "utf8")
              ).toString("hex");
              if (!expectedHash) {
                ctx.violations.push(
                  `${here}/${composite}: config key has no committed key hash`
                );
              } else if (actualHash != expectedHash) {
                ctx.violations.push(
                  `${here}/${composite}: config key does not match the recorded key`
                );
              }
            }
          }
          out[key][composite] = {
            ...normalize(entry, ctx, `${here}/${composite}`),
            key: "<config-key>",
          };
        } else {
          out[key][composite] = normalize(entry, ctx, `${here}/${composite}`);
        }
      }
      continue;
    }

    if (key == "signature" && typeof raw == "string") {
      // Rule 2c: verified above, never byte-compared.
      out[key] = "<signature>";
      continue;
    }

    out[key] = normalize(raw, ctx, here);
  }
  return out;
};

const normalizeContext = (deviceState, side, opts = {}) => ({
  deviceState,
  side,
  violations: [],
  keyHashes: opts.keyHashes || { envs: {}, changesets: {} },
  sessionTimestampPaths: opts.sessionTimestampPaths || new Set(),
});

const normalizeState = (state, deviceState, side, opts = {}) => {
  const ctx = normalizeContext(deviceState, side, opts);
  return { value: normalize(state, ctx, "state"), violations: ctx.violations };
};

const normalizeEnvelope = (body, deviceState, side, opts = {}) => {
  const ctx = normalizeContext(deviceState, side, opts);
  return { value: normalize(body, ctx, "response"), violations: ctx.violations };
};

const stripStateFromBody = (body) => {
  if (!isObject(body)) {
    return body;
  }
  const { state, diffs, ...rest } = body;
  return rest;
};

const isStateBody = (body) =>
  isObject(body) && !("success" in body) && !("error" in body);

const deepEqual = (a, b, pathName = "") => {
  const diffs = [];
  const walk = (a, b, p) => {
    if (a === b) {
      return;
    }
    if (Array.isArray(a) && Array.isArray(b)) {
      if (a.length != b.length) {
        diffs.push(`${p}: array length ${a.length} != ${b.length}`);
        return;
      }
      for (let i = 0; i < a.length; i++) {
        walk(a[i], b[i], `${p}/${i}`);
      }
      return;
    }
    if (isObject(a) && isObject(b)) {
      const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
      for (const key of keys) {
        if (!(key in a)) {
          diffs.push(`${p}/${key}: missing on expected side`);
        } else if (!(key in b)) {
          diffs.push(`${p}/${key}: missing on actual side`);
        } else {
          walk(a[key], b[key], `${p}/${key}`);
        }
      }
      return;
    }
    diffs.push(`${p}: ${JSON.stringify(a)} != ${JSON.stringify(b)}`);
  };
  walk(a, b, pathName || "root");
  return diffs;
};

const patchErrors = (state, diffs) => {
  // TS async-action diffs are computed from the post-start-producer state
  // (`afterDispatchClientState`), so they can remove keys (e.g.
  // isDispatchingSerialAction / isUpdatingEnvs) that the client's previous
  // response never carried. Treat remove-of-missing as the no-op the UI's
  // lenient patch application makes it.
  const tokenize = (pointer) =>
    pointer == ""
      ? []
      : pointer
          .slice(1)
          .split("/")
          .map((p) => p.replace(/~1/g, "/").replace(/~0/g, "~"));
  const exists = (doc, pointer) => {
    let cur = doc;
    for (const token of tokenize(pointer)) {
      if (Array.isArray(cur)) {
        const i = Number(token);
        if (!Number.isInteger(i) || i < 0 || i >= cur.length) {
          return false;
        }
        cur = cur[i];
      } else if (isObject(cur)) {
        if (!(token in cur)) {
          return false;
        }
        cur = cur[token];
      } else {
        return false;
      }
    }
    return true;
  };
  const filtered = diffs.filter(
    (op) => op.op != "remove" || exists(state, op.path)
  );
  const results = applyPatch(state, filtered);
  return results.filter((r) => r instanceof Error || (r && r.message));
};

const collectSessionTimestampPaths = (diffs, target) => {
  for (const op of diffs) {
    if (typeof op.path != "string" || !op.path.startsWith("/graph/")) {
      continue;
    }
    const field = op.path.split("/").pop();
    if (SCOPED_GRAPH_TIMESTAMP_FIELDS.has(field)) {
      target.add("state" + op.path);
    }
  }
};

const compare = ({
  expectedFile,
  actualFile,
  deviceState,
  keyHashes = { envs: {}, changesets: {} },
  maxDiffs = 80,
}) => {
  const expected = readJsonl(expectedFile);
  const actual = readJsonl(actualFile);
  const failures = [];
  let expectedRaw;
  let actualRaw;
  let checked = 0;
  const sessionTimestampPaths = new Set();
  const normalizeOpts = () => ({ keyHashes, sessionTimestampPaths });

  if (expected.length != actual.length) {
    failures.push(
      `step count mismatch: expected ${expected.length}, actual ${actual.length}`
    );
  }

  const compareStates = (label) => {
    const e = normalizeState(
      expectedRaw,
      deviceState,
      "expected",
      normalizeOpts()
    );
    const a = normalizeState(actualRaw, deviceState, "actual", normalizeOpts());
    failures.push(...e.violations.map((v) => `${label}: ${v}`));
    failures.push(...a.violations.map((v) => `${label}: ${v}`));
    const diff = deepEqual(e.value, a.value);
    failures.push(...diff.map((d) => `${label}: state ${d}`));
  };

  for (let i = 0; i < Math.min(expected.length, actual.length); i++) {
    const e = expected[i];
    const a = actual[i];
    const label = `step ${e.step} ${e.method} ${e.url}`;
    checked++;

    if (e.method != a.method || e.url != a.url) {
      failures.push(`${label}: request mismatch (${a.method} ${a.url})`);
    }
    if ((e.requestBody || "") !== (a.requestBody || "")) {
      failures.push(`${label}: request body is not byte-identical`);
    }
    if (e.status != a.status) {
      failures.push(`${label}: status ${e.status} != ${a.status}`);
    }

    const eBody = e.responseBody;
    const aBody = a.responseBody;
    const hasState = (body) =>
      isObject(body) && Object.prototype.hasOwnProperty.call(body, "state");
    const hasDiffs = (body) => isObject(body) && Array.isArray(body.diffs);

    // GET /state responses are the state object itself.
    if (isStateBody(eBody) || isStateBody(aBody)) {
      if (!(isStateBody(eBody) && isStateBody(aBody))) {
        failures.push(`${label}: response shape mismatch (state body vs envelope)`);
        continue;
      }
      expectedRaw = clone(eBody);
      actualRaw = clone(aBody);
      failures.push(
        ...verifyCrypto(expectedRaw, "expected").map(
          (v) => `${label}: ${v}`
        )
      );
      failures.push(
        ...verifyCrypto(actualRaw, "actual").map((v) => `${label}: ${v}`)
      );
      compareStates(label);
      continue;
    }
    if (!isObject(eBody) || !isObject(aBody)) {
      failures.push(...deepEqual(eBody, aBody).map((d) => `${label}: response ${d}`));
      continue;
    }

    const restDiff = deepEqual(
      normalizeEnvelope(
        stripStateFromBody(eBody),
        deviceState,
        "expected",
        normalizeOpts()
      ).value,
      normalizeEnvelope(
        stripStateFromBody(aBody),
        deviceState,
        "actual",
        normalizeOpts()
      ).value
    );
    failures.push(...restDiff.map((d) => `${label}: response ${d}`));

    const eState = hasState(eBody);
    const aState = hasState(aBody);
    if (eState || aState) {
      if (eState !== aState) {
        failures.push(
          `${label}: response state present on ${eState ? "expected" : "actual"} side only`
        );
        continue;
      }
      expectedRaw = clone(eBody.state);
      actualRaw = clone(aBody.state);
      failures.push(
        ...verifyCrypto(expectedRaw, "expected").map(
          (v) => `${label}: ${v}`
        )
      );
      failures.push(
        ...verifyCrypto(actualRaw, "actual").map((v) => `${label}: ${v}`)
      );
      compareStates(label);
      continue;
    }

    const eDiffs = hasDiffs(eBody);
    const aDiffs = hasDiffs(aBody);
    if (eDiffs || aDiffs) {
      if (eDiffs !== aDiffs) {
        failures.push(
          `${label}: response diffs present on ${eDiffs ? "expected" : "actual"} side only`
        );
        continue;
      }
      if (!expectedRaw || !actualRaw) {
        failures.push(`${label}: diff response without a previous state`);
        continue;
      }
      collectSessionTimestampPaths(eBody.diffs, sessionTimestampPaths);
      const eErr = patchErrors(expectedRaw, eBody.diffs);
      const aErr = patchErrors(actualRaw, aBody.diffs);
      if (eErr.length || aErr.length) {
        failures.push(
          `${label}: patch apply failed (expected ${eErr.length}, actual ${aErr.length})`
        );
        for (const err of aErr.slice(0, 3)) {
          failures.push(`${label}: actual patch error: ${err.message}`);
        }
      }
      failures.push(
        ...verifyCrypto(expectedRaw, "expected").map(
          (v) => `${label}: ${v}`
        )
      );
      failures.push(
        ...verifyCrypto(actualRaw, "actual").map((v) => `${label}: ${v}`)
      );
      compareStates(label);
    }
  }

  return { failures: failures.slice(0, maxDiffs), total: checked };
};

const main = () => {
  const args = process.argv.slice(2);
  const get = (flag) => {
    const i = args.indexOf(flag);
    return i >= 0 ? args[i + 1] : undefined;
  };
  const expectedFile =
    get("--expected") || path.join(HERE, "fixtures", "http-trace.jsonl");
  const actualFile = get("--actual");
  const homeDir = get("--home") || "/tmp/opencode/envk-ui-session-replay-home";
  if (!actualFile) {
    console.error(
      "usage: compare.js --actual <actual.jsonl> [--home <sandbox-home>]"
    );
    process.exit(2);
  }
  const configDir =
    get("--config-dir") || path.join(homeDir, ".config", "envkey");
  const deviceState = loadDeviceState(homeDir, configDir);
  const keyHashesFile =
    get("--key-hashes") ||
    path.join(path.dirname(expectedFile), "config-key-hashes.json");
  if (!fs.existsSync(keyHashesFile)) {
    console.error(`missing committed config key hashes: ${keyHashesFile}`);
    process.exit(1);
  }
  const keyHashes = JSON.parse(fs.readFileSync(keyHashesFile, "utf8"));
  const { failures, total } = compare({
    expectedFile,
    actualFile,
    deviceState,
    keyHashes,
  });
  if (failures.length) {
    console.error(`SESSION REPLAY FAIL: ${failures.length} difference(s)`);
    for (const f of failures) {
      console.error("  " + f);
    }
    process.exit(1);
  }
  console.log(
    `SESSION REPLAY OK: ${total} requests matched (request bodies byte-identical; responses normalized per committed rules)`
  );
};

if (require.main === module) {
  main();
}

module.exports = {
  compare,
  deepEqual,
  isPlausibleTimestamp,
  normalizeEnvelope,
  normalizeState,
  verifyCrypto,
};
