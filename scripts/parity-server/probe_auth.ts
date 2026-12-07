#!/usr/bin/env ts-node
/**
 * Spike probe: register a fresh community user via the in-process core engine
 * (test_core), extract the device auth, and verify it authenticates a raw
 * HTTP /action call. Throwaway — validates the authenticated-capture path.
 *
 * Run (from repo root):
 *   NODE_EXTRA_CA_CERTS=~/.local/share/mkcert/rootCA.pem \
 *   TS_NODE_PROJECT=public/app/tests/tsconfig.json \
 *   npx ts-node --transpile-only -r tsconfig-paths/register \
 *     scripts/parity-server/probe_auth.ts
 */

import * as path from "path";
import * as fs from "fs";
import * as http from "http";
import dotenv from "dotenv";

// --- load community dev env (mirrors scripts/parity/seed_dotenv.ts) ---
const EXPRESS_DIR = path.resolve(__dirname, "../../public/app/api/runtimes/express");
dotenv.config({ path: path.join(EXPRESS_DIR, ".env") });
dotenv.config({ path: path.join(EXPRESS_DIR, ".community.env") });

import {
  dispatch,
  getState,
  setApiHost,
  getTestId,
} from "../../public/app/test_core/src/test_core";
import { getDefaultOrgSettings } from "@core/lib/client/defaults";
import { getActiveVerificationsWithEmail } from "@api_shared/models/email_verifications";
import { Api, Client } from "@core/types";
import nacl from "tweetnacl";
import naclUtil from "tweetnacl-util";

const ok = (label: string, res: Client.DispatchResult) => {
  if (!res.success) {
    console.error(`${label} FAILED`, JSON.stringify(res.resultAction));
    process.exit(1);
  }
  console.log(`${label} ok`);
};

const httpPost = (
  port: number,
  body: any
): Promise<{ status: number; body: any }> =>
  new Promise((resolve, reject) => {
    const req = http.request(
      {
        hostname: "localhost",
        port,
        path: "/action",
        method: "POST",
        headers: { "content-type": "application/json" },
      },
      (res) => {
        let data = "";
        res.on("data", (c) => (data += c));
        res.on("end", () => {
          let parsed: any = null;
          try {
            parsed = JSON.parse(data);
          } catch {
            parsed = data;
          }
          resolve({ status: res.statusCode || 0, body: parsed });
        });
      }
    );
    req.on("error", reject);
    req.write(JSON.stringify(body));
    req.end();
  });

const main = async () => {
  const hostUrl = process.env.DOMAIN;
  if (!hostUrl) throw new Error("Missing DOMAIN");
  setApiHost(hostUrl);

  const communityAuth = process.env.COMMUNITY_AUTH_DEV_ONLY;
  if (!communityAuth) throw new Error("Missing COMMUNITY_AUTH_DEV_ONLY");

  const email = `spike-${Date.now()}@spike.local`;
  const store = getTestId();

  // 1. email verification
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

  // 2. register org + user + device
  res = await dispatch(
    {
      type: Client.ActionType.REGISTER,
      payload: {
        test: true,
        user: { firstName: "Spike", lastName: "Probe", email },
        org: { name: "Spike Org", settings: getDefaultOrgSettings() },
        device: { name: "spike-device" },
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

  // 3. approve own device
  res = await dispatch(
    { type: Client.ActionType.APPROVE_DEVICES, payload: [{ granteeId: userId }] },
    userId,
    store
  );
  ok("APPROVE_DEVICES", res);

  // 4. extract auth
  const state = getState(userId, store);
  const auth = state.orgUserAccounts[userId] as Client.ClientUserAuth;
  if (!auth || !auth.token) {
    console.error("no auth token in state; orgUserAccounts keys:", Object.keys(state.orgUserAccounts));
    console.error("state sample:", JSON.stringify(Object.keys(state)));
    process.exit(1);
  }
  console.log("auth extracted:", {
    userId: auth.userId,
    orgId: auth.orgId,
    deviceId: auth.deviceId,
    tokenPrefix: auth.token.slice(0, 8) + "...",
    hasSigningKey: Boolean(auth.privkey?.keys?.signingKey),
  });

  // persist auth for the capture step (local spike artifact only)
  const authPath = path.resolve(__dirname, ".auth.json");
  fs.writeFileSync(
    authPath,
    JSON.stringify(
      {
        token: auth.token,
        userId: auth.userId,
        orgId: auth.orgId,
        deviceId: auth.deviceId,
        signingKey: auth.privkey.keys.signingKey,
        hostUrl,
      },
      null,
      2
    )
  );
  console.log("wrote", authPath);

  // 5. build signed tokenAuthParams (mirrors core/src/lib/client/auth.ts)
  const toSign = [auth.token, auth.userId, auth.orgId, auth.deviceId];
  const signature = naclUtil.encodeBase64(
    nacl.sign.detached(
      naclUtil.decodeUTF8(JSON.stringify(toSign)),
      naclUtil.decodeBase64(auth.privkey.keys.signingKey)
    )
  );
  const metaAuth = {
    type: "tokenAuthParams",
    token: auth.token,
    userId: auth.userId,
    orgId: auth.orgId,
    deviceId: auth.deviceId,
    signature,
  };

  // 6. verify the auth authenticates a raw HTTP call.
  //    FETCH_ENVS with no env parents -> should authenticate (not 401) and
  //    return an empty/valid result rather than "No handler" / "Auth required".
  const port = 3014;
  const probe = await httpPost(port, {
    type: Api.ActionType.FETCH_ENVS,
    payload: { byEnvParentId: {} },
    meta: { auth: metaAuth, graphUpdatedAt: state.graph[orgId]?.graphUpdatedAt },
  });
  console.log("FETCH_ENVS probe ->", probe.status, JSON.stringify(probe.body).slice(0, 300));

  if (probe.status === 401) {
    console.error("AUTH FAILED (401) — signature or token rejected");
    process.exit(1);
  }
  console.log("AUTH OK — authenticated raw HTTP call accepted");
  process.exit(0);
};

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
