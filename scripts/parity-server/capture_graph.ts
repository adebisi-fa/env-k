#!/usr/bin/env ts-node
/**
 * Permitted-graph capture — golden fixtures for the getUserGraph port (C3).
 *
 * Loads a real org's graph from the dev DB and records getUserGraph(orgGraph,
 * userId, deviceId) for every user (orgUser + cliUser), plus getApiUserGraph for
 * the creator. These are the oracle the Go permitted-graph port is diffed against.
 *
 * Run (from repo root):
 *   TS_NODE_PROJECT=public/app/tests/tsconfig.json \
 *   npx ts-node --transpile-only -r tsconfig-paths/register \
 *     scripts/parity-server/capture_graph.ts --org <orgId> --out scripts/parity-server/fixtures-graph
 */
import * as path from "path";
import * as fs from "fs";
import dotenv from "dotenv";

const EXPRESS_DIR = path.resolve(__dirname, "../../public/app/api/runtimes/express");
dotenv.config({ path: path.join(EXPRESS_DIR, ".env") });
dotenv.config({ path: path.join(EXPRESS_DIR, ".community.env") });

// required after dotenv.config(): the db module initializes its pool at import
// time and exits when DATABASE_* is missing
/* eslint-disable @typescript-eslint/no-var-requires */
const { getPool } = require("../../public/app/api/shared/src/db");
const { getOrgGraph, getApiUserGraph } = require("../../public/app/api/shared/src/graph");
const { registerVerifyLicenseFn } = require("../../public/app/api/shared/src/billing");
const { getCommunityLicense } = require("../../public/app/api/community/src/community_license");
const { getUserGraph } = require("@core/lib/graph");

// the community runtime registers this at boot; getApiUserGraph needs it
registerVerifyLicenseFn(getCommunityLicense);

// fixed clock so the fixture is reproducible
const NOW = 1796000000000;

const argv = process.argv.slice(2);
const arg = (name: string, dflt?: string) => {
  const i = argv.indexOf(`--${name}`);
  return i >= 0 ? argv[i + 1] : dflt;
};

(async () => {
  const pool = getPool();
  const orgId = arg("org");
  if (!orgId) throw new Error("--org <orgId> required");
  const outDir = arg("out", "scripts/parity-server/fixtures-graph")!;

  const orgGraph = await getOrgGraph(orgId, { transactionConnOrPool: pool });

  // every user in the org (orgUser + cliUser), each with its devices
  const users = Object.values(orgGraph).filter(
    (o: any) => o.type === "orgUser" || o.type === "cliUser"
  ) as any[];
  const devicesByUser: Record<string, string[]> = {};
  for (const d of Object.values(orgGraph) as any[]) {
    if (d.type === "orgUserDevice") (devicesByUser[d.userId] ??= []).push(d.id);
  }

  const captures = users.map((u) => {
    const deviceIds = devicesByUser[u.id] ?? [];
    const capture = (deviceId: string | undefined) => ({
      deviceId: deviceId ?? null,
      userGraph: getUserGraph(orgGraph, u.id, deviceId),
      apiUserGraph: getApiUserGraph(orgGraph, orgId, u.id, deviceId, NOW),
    });
    return {
      userId: u.id,
      userType: u.type,
      orgRoleId: u.orgRoleId,
      // base capture (no device) + one per device (device affects localKeys view)
      cases: [capture(undefined), ...deviceIds.map(capture)],
    };
  });

  fs.mkdirSync(outDir, { recursive: true });
  const out = {
    orgId,
    capturedAt: "static-fixture",
    now: NOW,
    // the exact input the Go port must be fed so the fixture stays reproducible
    // without the dev DB
    orgGraph,
    users: captures,
  };
  const file = path.join(outDir, `${orgId}.json`);
  fs.writeFileSync(file, JSON.stringify(out, null, 2) + "\n");
  console.log(
    `wrote ${file}: ${users.length} users, ` +
      `${captures.reduce((n, c) => n + c.cases.length, 0)} userGraph captures`
  );
  process.exit(0);
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
