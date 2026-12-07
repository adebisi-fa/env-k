// Turn a raw `ENVK_UI_TRACE_FILE` recording into the committed UI-session
// fixtures.
//
// Raw recording -> fixtures:
//   - HTTP /state + /action entries become `fixtures/http-trace.jsonl`
//     (replay contract), renumbered from 1 in recorded order.
//   - WebSocket entries become `fixtures/ws-messages.jsonl` (informational;
//     WS remains task 4.3).
//   - Secret-bearing response fields are replaced with documented placeholders
//     and the UA token is masked. The replay comparator re-validates secrets
//     against the committed sandbox device state instead of byte-comparing.
//
// The raw file is never committed; it lives in the recording sandbox only.

const crypto = require("crypto");
const fs = require("fs");
const path = require("path");

const HERE = __dirname;

const readJsonl = (file) =>
  fs
    .readFileSync(file, "utf8")
    .split("\n")
    .filter((line) => line.trim())
    .map((line, i) => {
      try {
        return JSON.parse(line);
      } catch (err) {
        throw new Error(`${file}:${i + 1}: invalid JSON line: ${err.message}`);
      }
    });

const deepClone = (value) => JSON.parse(JSON.stringify(value));

const CONFIG_KEY_RE = /^[1-9A-HJ-NP-Za-km-z]{22}$/;
const sha256Hex = (value) =>
  crypto.createHash("sha256").update(value, "utf8").digest("hex");

const recordKeyHash = (keyHashes, bucket, composite, key) => {
  if (!CONFIG_KEY_RE.test(key)) {
    return;
  }
  const hash = sha256Hex(key);
  const existing = keyHashes[bucket][composite];
  if (existing && existing != hash) {
    throw new Error(
      `${bucket}/${composite}: two different config keys in one recording`
    );
  }
  keyHashes[bucket][composite] = hash;
};

const maskSecrets = (body, keyHashes) => {
  const walk = (node) => {
    if (Array.isArray(node)) {
      return node.map(walk);
    }
    if (!node || typeof node != "object") {
      return node;
    }
    const out = {};
    for (const [key, value] of Object.entries(node)) {
      if (key == "orgUserAccounts" && value && typeof value == "object" && !Array.isArray(value)) {
        out[key] = {};
        for (const [accountId, auth] of Object.entries(value)) {
          if (auth && typeof auth == "object") {
            out[key][accountId] = {
              ...walk(auth),
              ...(auth.token ? { token: "<session-token>" } : {}),
              ...(auth.privkey ? { privkey: "<device-privkey>" } : {}),
            };
          } else {
            out[key][accountId] = auth;
          }
        }
        continue;
      }
      if ((key == "envs" || key == "changesets") && value && typeof value == "object" && !Array.isArray(value)) {
        out[key] = {};
        for (const [composite, entry] of Object.entries(value)) {
          if (entry && typeof entry == "object" && entry.key) {
            recordKeyHash(keyHashes, key, composite, entry.key);
            out[key][composite] = { ...walk(entry), key: "<config-key>" };
          } else {
            out[key][composite] = walk(entry);
          }
        }
        continue;
      }
      out[key] = walk(value);
    }
    return out;
  };
  return walk(body);
};

const phaseFor = (entry) => {
  if (entry.method == "GET") {
    return "read-state";
  }
  let action;
  try {
    action = JSON.parse(entry.requestBody).action;
  } catch (err) {
    return "action";
  }
  const type = (action && action.type) || "";
  if (type.endsWith("REFRESH_SESSION")) return "login-bootstrap";
  if (type.endsWith("FETCH_ENVS")) return "read-vars";
  if (type.endsWith("UPDATE_ENTRY_VAL")) return "write-var";
  if (type.endsWith("COMMIT_ENVS")) return "commit";
  if (type.includes("SET_UI_LAST_SELECTED")) return "select";
  return "action";
};

const main = () => {
  const rawPath = process.argv[2];
  if (!rawPath) {
    console.error("usage: finalize_trace.js <raw-trace.jsonl> [out-dir]");
    process.exit(2);
  }
  const fixturesDir = process.argv[3]
    ? path.resolve(process.argv[3])
    : path.join(HERE, "fixtures");
  fs.mkdirSync(fixturesDir, { recursive: true });

  const raw = readJsonl(rawPath);
  const keyHashes = { envs: {}, changesets: {} };
  const http = [];
  const ws = [];
  for (const entry of raw) {
    if (entry.kind == "http") {
      http.push(entry);
    } else if (entry.kind == "ws") {
      ws.push(entry);
    }
  }
  if (http.length == 0) {
    throw new Error("raw trace contains no HTTP entries");
  }

  const steps = http.map((entry, i) => {
    const requestBody = entry.request.body || "";
    const maskedResponse = maskSecrets(entry.response.body, keyHashes);
    return {
      step: i + 1,
      method: entry.request.method,
      url: entry.request.url,
      requestBody,
      status: entry.response.status,
      responseBody: maskedResponse,
      phase: phaseFor({
        method: entry.request.method,
        requestBody,
      }),
    };
  });

  const writeJsonl = (file, rows) =>
    fs.writeFileSync(file, rows.map((r) => JSON.stringify(r)).join("\n") + "\n");

  writeJsonl(path.join(fixturesDir, "http-trace.jsonl"), steps);
  fs.writeFileSync(
    path.join(fixturesDir, "config-key-hashes.json"),
    JSON.stringify(keyHashes, null, 2) + "\n"
  );

  const wsRows = ws.map((entry, i) => ({
    seq: i + 1,
    type: entry.message && entry.message.type,
    message: entry.message,
  }));
  writeJsonl(path.join(fixturesDir, "ws-messages.jsonl"), wsRows);

  const actionSteps = steps
    .filter((s) => s.method == "POST")
    .map((s) => {
      let type = "";
      try {
        type = JSON.parse(s.requestBody).action.type;
      } catch (err) {}
      return { step: s.step, action: type, phase: s.phase };
    });

  const manifest = {
    description:
      "Recorded desktop UI (Tauri) session against the frozen TS core process, replayed against the Go core process.",
    recorder:
      "public/app/client/core_process/src/lib/ui_trace.ts (ENVK_UI_TRACE_FILE)",
    recordedWith: {
      coreProcess: "TS CLI 2.5.0 (frozen oracle)",
      desktop: "envk 3.0.0 (Tauri debug build, task 4.1 shell)",
    },
    fixtureState: {
      db: "state/db-after-invite.sql",
      deviceState: [
        "state/envkey-file-store.json",
        "state/envkey-keystore-fallback.json",
      ],
      defaults: "state/default-state.json",
      configKeyHashes: "fixtures/config-key-hashes.json",
    },
    steps: steps.map((s) => ({
      step: s.step,
      phase: s.phase,
      request: s.method + " " + s.url,
      status: s.status,
    })),
    actionSteps,
    websocket: {
      file: "fixtures/ws-messages.jsonl",
      count: wsRows.length,
      replayed: false,
      note:
        "WS messages are recorded for completeness. The recorded UI steps converge through HTTP responses (the UI applies action diffs); WS state push remains task 4.3.",
    },
  };
  fs.writeFileSync(
    path.join(fixturesDir, "manifest.json"),
    JSON.stringify(manifest, null, 2) + "\n"
  );
  console.log(
    `wrote ${steps.length} HTTP steps and ${wsRows.length} WS messages to ${fixturesDir}`
  );
};

main();
