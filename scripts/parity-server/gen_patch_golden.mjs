/**
 * Generates the jsonpatch parity golden: a real user graph (the captured
 * REGISTER response), a mutated copy of it, and the patch the TS library
 * (rfc6902 createPatch) produces between the two. internal/jsonpatch must
 * produce the same operations.
 *
 * Run (from repo root):
 *   node scripts/parity-server/gen_patch_golden.mjs
 */
import fs from "fs";
import path from "path";
import { createRequire } from "module";
const require = createRequire(import.meta.url);
const dirname = import.meta.dirname;
const { createPatch } = require("rfc6902");

const inPath =
  process.env.AUTH_FIXTURE ||
  path.join(dirname, "fixtures-auth/auth_session.json");
const outDir = path.join(dirname, "fixtures-patch");

const clone = (o) => JSON.parse(JSON.stringify(o));

const exchanges = JSON.parse(fs.readFileSync(inPath, "utf8"));
const reg = exchanges.find(
  (e) => e.request && e.request.type === "envkey/api/REGISTER"
);
if (!reg) throw new Error("fixture has no REGISTER exchange");

const before = clone(reg.response.graph);
const after = clone(reg.response.graph);

const mustFind = (type) => {
  const id = Object.keys(after).find((k) => after[k].type === type);
  if (!id) throw new Error(`REGISTER fixture has no ${type}`);
  return id;
};

// one of each kind of edit the graph actions make
const orgKey = mustFind("org");
const org = after[orgKey];
org.name = "Renamed Org";
org.settings.auth.tokenExpirationMs = 1;

const appRoleId = mustFind("appRole");
delete after[appRoleId];

const userId = mustFind("orgUser");
after[userId].firstName = "Renamed";

const arerKey = mustFind("appRoleEnvironmentRole");
after[arerKey].permissions = [
  ...after[arerKey].permissions.slice(1),
  after[arerKey].permissions[0],
  "extra_permission",
];

const newAppId = "00000000-0000-4000-8000-000000000001";
after[newAppId] = {
  type: "app",
  id: newAppId,
  name: "New App",
  createdAt: 1796000000000,
  updatedAt: 1796000000000,
  adminsByEnvironmentId: {},
  localsUpdatedAtByUserId: { [userId]: 1796000000000 },
  envsUpdatedAt: null,
  isActive: true,
};

const envRoleId = Object.keys(after).find(
  (id) => after[id].type === "environmentRole"
);
after[envRoleId].settings = { autoCommit: true };

fs.mkdirSync(outDir, { recursive: true });
fs.writeFileSync(path.join(outDir, "before.json"), JSON.stringify(before, null, 2));
fs.writeFileSync(path.join(outDir, "after.json"), JSON.stringify(after, null, 2));
fs.writeFileSync(
  path.join(outDir, "patch.json"),
  JSON.stringify(createPatch(before, after), null, 2)
);
console.log(
  `wrote ${outDir}: ${Object.keys(before).length} -> ${
    Object.keys(after).length
  } objects, ${createPatch(before, after).length} ops`
);
