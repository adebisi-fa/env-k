#!/usr/bin/env ts-node
/**
 * Server wire-protocol capture — authenticated (spike).
 *
 * Registers a fresh community user via the in-process core engine (test_core),
 * then drives a representative session (register -> create app -> set env ->
 * fetch envs). Every client->API HTTP exchange is captured by wrapping
 * postApiAction (the single choke point for all API calls), giving real
 * authenticated request/response fixtures.
 *
 * Throwaway — feasibility validation for the server-go-port rewrite.
 *
 * Run (from repo root):
 *   NODE_EXTRA_CA_CERTS=~/.local/share/mkcert/rootCA.pem \
 *   TS_NODE_PROJECT=public/app/tests/tsconfig.json \
 *   npx ts-node --transpile-only -r tsconfig-paths/register \
 *     scripts/parity-server/capture_auth.ts --out scripts/parity-server/fixtures
 */

import * as path from "path";
import * as fs from "fs";
import dotenv from "dotenv";

// --- 1. load community dev env (mirrors scripts/parity/seed_dotenv.ts) ---
const EXPRESS_DIR = path.resolve(
  __dirname,
  "../../public/app/api/runtimes/express"
);
dotenv.config({ path: path.join(EXPRESS_DIR, ".env") });
dotenv.config({ path: path.join(EXPRESS_DIR, ".community.env") });

// --- 2. wrap postApiAction BEFORE test_core loads (handler.ts resolves the
//        module lazily at call time, so the patch is picked up) ---
// eslint-disable-next-line @typescript-eslint/no-var-requires
const actions = require("@core_proc/lib/actions");

interface Capture {
  seq: number;
  request: any;
  response?: any;
  error?: { message?: string; type?: string };
  ms: number;
}
const captures: Capture[] = [];
let seq = 0;

const origPost = actions.postApiAction;
actions.postApiAction = async (action: any, ...rest: any[]) => {
  const start = Date.now();
  try {
    const res = await origPost(action, ...rest);
    captures.push({ seq: seq++, request: action, response: res, ms: Date.now() - start });
    return res;
  } catch (err: any) {
    captures.push({
      seq: seq++,
      request: action,
      error: { message: err?.message, type: err?.type },
      ms: Date.now() - start,
    });
    throw err;
  }
};

// --- 3. now load the core engine + helpers (uses patched postApiAction) ---
// eslint-disable-next-line @typescript-eslint/no-var-requires
const {
  dispatch,
  getState,
  setApiHost,
  getTestId,
} = require("../../public/app/test_core/src/test_core");
// eslint-disable-next-line @typescript-eslint/no-var-requires
const { getDefaultOrgSettings } = require("@core/lib/client/defaults");
// eslint-disable-next-line @typescript-eslint/no-var-requires
const { getActiveVerificationsWithEmail } = require("@api_shared/models/email_verifications");
// eslint-disable-next-line @typescript-eslint/no-var-requires
const { Api, Client } = require("@core/types");
// eslint-disable-next-line @typescript-eslint/no-var-requires
const { getEnvWithMeta } = require("@core/lib/client/envs");
// eslint-disable-next-line @typescript-eslint/no-var-requires
const R = require("ramda");
// eslint-disable-next-line @typescript-eslint/no-var-requires
const { graphTypes, getEnvironmentsByEnvParentId } = require("@core/lib/graph");

const ok = (label: string, res: any) => {
  if (!res.success) {
    console.error(`${label} FAILED`, JSON.stringify(res.resultAction));
    process.exit(1);
  }
  console.log(`${label} ok`);
};

// Normalize dynamic values so fixtures are deterministic across runs.
// Spike-grade heuristics: over-normalization is acceptable (we validate wire
// STRUCTURE, not exact crypto material). Fixed literals like app/env names
// contain hyphens/underscores and are left intact.
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const UUID_GLOBAL_RE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi;
const ISO_TS_RE = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}/;
// epoch-ms timestamps (13 digits, plausible range)
const EPOCH_MS_RE = /^1[0-9]{12}$/;
// base64-ish (keys, signatures, signed payloads)
const B64_RE = /^[A-Za-z0-9+/]{16,}={0,2}$/;
// short random tokens (auth token, email verification token)
const TOKEN_RE = /^[A-Za-z0-9]{20,32}$/;
const EMAIL_RE = /^[^@\s]+@[^@\s]+$/;

function normalize(obj: any, key?: string): any {
  if (typeof obj === "string") {
    if (ISO_TS_RE.test(obj)) return "<TIMESTAMP>";
    if (UUID_RE.test(obj)) return "<UUID>";
    // UUIDs embedded in strings (e.g. RFC6902 JSON-Patch paths "/<uuid>/field")
    const uuidReplaced = obj.replace(UUID_GLOBAL_RE, "<UUID>");
    if (uuidReplaced !== obj) return uuidReplaced;
    if (EMAIL_RE.test(obj)) return "<EMAIL>";
    // `type` fields are protocol identifiers (action/response types), not crypto
    // material — never B64-normalize them or the parity oracle loses the very
    // field it must verify (e.g. "envkey/api/REGISTER", "envsAndOrChangesets")
    if (key !== "type" && B64_RE.test(obj)) return "<B64>";
    if (key !== "type" && TOKEN_RE.test(obj)) return "<TOKEN>";
    return obj;
  }
  if (typeof obj === "number") {
    if (EPOCH_MS_RE.test(String(obj))) return "<TS_NUM>";
    return obj;
  }
  if (Array.isArray(obj)) return obj.map((v) => normalize(v));
  if (obj && typeof obj === "object") {
    const entries: [string, any][] = [];
    for (const [k, v] of Object.entries(obj)) {
      // normalize UUID substrings in keys (composite keys like "<uuid>||env",
      // "<uuid>|<uuid>||env"); graph/env blobs are keyed by id
      const nk = k.replace(UUID_GLOBAL_RE, "<UUID>");
      entries.push([nk, normalize(v, k)]);
    }
    // sort by normalized key, then by normalized value within each key group,
    // so collision suffixes (#0, #1, ...) are assigned deterministically even
    // though server blob ordering is non-deterministic across runs (spike
    // finding — see docs/server-protocol-spike.md)
    entries.sort((a, b) => {
      if (a[0] !== b[0]) return a[0] < b[0] ? -1 : 1;
      const sa = JSON.stringify(a[1]);
      const sb = JSON.stringify(b[1]);
      return sa < sb ? -1 : sa > sb ? 1 : 0;
    });
    const out: any = {};
    const seen: Record<string, number> = {};
    for (const [k, v] of entries) {
      // guard against distinct raw keys collapsing to the same normalized key
      // (e.g. two env parents both yielding "<UUID>||env"); keep a deterministic
      // count so a collision can't silently drop an entry
      const n = seen[k] || 0;
      seen[k] = n + 1;
      out[n === 0 ? k : `${k}#${n}`] = v;
    }
    return out;
  }
  return obj;
}

const main = async () => {
  const hostUrl = process.env.DOMAIN;
  if (!hostUrl) throw new Error("Missing DOMAIN");
  setApiHost(hostUrl);

  const communityAuth = process.env.COMMUNITY_AUTH_DEV_ONLY;
  if (!communityAuth) throw new Error("Missing COMMUNITY_AUTH_DEV_ONLY");

  const email = `spikecap-${Date.now()}@spike.local`;
  const store = getTestId();

  // --- register org + user + device ---
  let res = await dispatch(
    {
      type: Api.ActionType.CREATE_EMAIL_VERIFICATION,
      payload: { authType: "sign_up", email, communityAuth },
    },
    undefined
  );
  ok("CREATE_EMAIL_VERIFICATION", res);

  const ev = (await getActiveVerificationsWithEmail(email, undefined))[0];
  if (!ev) throw new Error("no email verification row");

  res = await dispatch(
    {
      type: Client.ActionType.REGISTER,
      payload: {
        test: true,
        user: { firstName: "Spike", lastName: "Cap", email },
        org: { name: "Spike Capture Org", settings: getDefaultOrgSettings() },
        device: { name: "spike-capture-device" },
        provider: "email",
        emailVerificationToken: ev.token,
        hostType: "community",
        communityAuth,
      },
    },
    undefined
  );
  ok("REGISTER", res);
  const { userId, orgId } = (res.resultAction as any).payload as {
    userId: string;
    orgId: string;
  };

  res = await dispatch(
    { type: Client.ActionType.APPROVE_DEVICES, payload: [{ granteeId: userId }] },
    userId,
    store
  );
  ok("APPROVE_DEVICES", res);

  // --- create an app (graph mutation -> graphDiffs response) ---
  res = await dispatch(
    {
      type: Client.ActionType.CREATE_APP,
      payload: { name: "spike-capture-app", settings: { autoCaps: true } },
    },
    userId,
    store
  );
  ok("CREATE_APP", res);
  const app = R.last(
    R.sortBy(
      R.prop("createdAt"),
      graphTypes(res.state.graph).apps.filter(R.propEq("name", "spike-capture-app"))
    )
  );

  // --- set an env value + commit (gives a second graph mutation) ---
  const environmentsByRoleName = R.indexBy(
    ({ environmentRoleId }: any) =>
      (res.state.graph[environmentRoleId] as any).name,
    (getEnvironmentsByEnvParentId(res.state.graph)[app.id] ?? []).filter(
      (e: any) => !e.isSub
    )
  );
  const development = environmentsByRoleName["Development"];

  res = await dispatch(
    {
      type: Client.ActionType.IMPORT_ENVIRONMENT,
      payload: {
        envParentId: app.id,
        environmentId: development.id,
        parsed: { SPIKE_KEY: "spike-value" },
      },
    },
    userId,
    store
  );
  ok("IMPORT_ENVIRONMENT", res);

  res = await dispatch(
    {
      type: Client.ActionType.COMMIT_ENVS,
      payload: {
        message: "spike capture commit",
        pendingEnvironmentIds: [development.id],
      },
    },
    userId,
    store
  );
  ok("COMMIT_ENVS", res);

  // --- fetch envs (authenticated read) ---
  res = await dispatch(
    {
      type: Client.ActionType.FETCH_ENVS,
      payload: { byEnvParentId: { [app.id]: { envs: true } } },
    },
    userId,
    store
  );
  ok("FETCH_ENVS", res);

  // --- write fixtures ---
  const outDir = process.argv.includes("--out")
    ? process.argv[process.argv.indexOf("--out") + 1]
    : path.resolve(__dirname, "fixtures");
  fs.mkdirSync(outDir, { recursive: true });

  const normalized = captures.map((c) => ({
    seq: c.seq,
    request: normalize(c.request),
    ...(c.response !== undefined ? { response: normalize(c.response) } : {}),
    ...(c.error ? { error: c.error } : {}),
  }));

  const outPath = path.join(outDir, "auth_session.json");
  fs.writeFileSync(outPath, JSON.stringify(normalized, null, 2) + "\n");
  console.log(`\ncaptured ${captures.length} authenticated exchanges -> ${outPath}`);

  // summary of action types seen
  const types = captures.map((c) => c.request?.type);
  console.log("action types:", JSON.stringify(types));

  process.exit(0);
};

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
