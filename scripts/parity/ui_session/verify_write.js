// Post-replay write verification: read the committed environment back from the
// local API with the fixture device key and decrypt it. This proves the Go
// core's COMMIT_ENVS wrote a real, decryptable update (the replay comparator
// only sees the core-process response state).
//
// usage: verify_write.js [--home DIR] [--entry PARITY_KEY3]
//                        [--expect parity-value-3-staging-edited]
//
// Synthetic fixture data only; no token/key material is printed.

const nacl = require("tweetnacl");
const naclUtil = require("tweetnacl-util");

const { loadDeviceState } = require("./lib/device_state");

const arg = (args, flag, fallback) => {
  const i = args.indexOf(flag);
  return i >= 0 ? args[i + 1] : fallback;
};

const main = async () => {
  const args = process.argv.slice(2);
  const home = arg(args, "--home", "/tmp/opencode/envk-ui-session-go-home");
  const entryKey = arg(args, "--entry", "PARITY_KEY3");
  const expect = arg(args, "--expect", "parity-value-3-staging-edited");
  const appId = arg(args, "--app", "3cfe1dee-5191-4c62-af80-31509f53ed99");
  const envId = arg(args, "--env", "34c1ef12-2421-4d11-a1ec-c0f1d6708d38");

  const device = loadDeviceState(home, `${home}/.config/envkey`);
  const account = Object.values(device.localState.orgUserAccounts)[0];
  const toSign = [account.token, account.userId, account.orgId, account.deviceId];
  const signature = naclUtil.encodeBase64(
    nacl.sign.detached(
      naclUtil.decodeUTF8(JSON.stringify(toSign)),
      naclUtil.decodeBase64(account.privkey.keys.signingKey)
    )
  );
  const auth = {
    type: "tokenAuthParams",
    token: account.token,
    userId: account.userId,
    orgId: account.orgId,
    deviceId: account.deviceId,
    signature,
  };
  const client = { clientName: "app", clientVersion: "3.0.0" };
  const post = async (action) => {
    const res = await fetch(`https://${account.hostUrl}/action`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(action),
    });
    if (!res.ok) {
      throw new Error(`API ${action.type} -> ${res.status}`);
    }
    return res.json();
  };

  const session = await post({
    type: "envkey/api/GET_SESSION",
    payload: {},
    meta: { loggableType: "fetchMetaAction", auth, client },
  });
  if (!session.graph) {
    throw new Error("GET_SESSION returned no graph");
  }
  const fetched = await post({
    type: "envkey/api/FETCH_ENVS",
    payload: { byEnvParentId: { [appId]: { envs: true } } },
    meta: {
      loggableType: "fetchMetaAction",
      auth,
      client,
      graphUpdatedAt: session.graphUpdatedAt,
    },
  });
  if (!fetched.envs) {
    throw new Error("FETCH_ENVS returned no envs");
  }
  const composite = `${envId}||env`;
  const keyEntry = fetched.envs.keys[composite];
  const blob = fetched.envs.blobs[composite];
  if (!keyEntry || !blob) {
    throw new Error(`no encrypted env for ${composite}`);
  }
  const encryptedBy = session.graph[keyEntry.encryptedById];
  if (!encryptedBy || !encryptedBy.pubkey) {
    throw new Error("encryptedById not in graph");
  }
  const keyBytes = nacl.box.open(
    naclUtil.decodeBase64(keyEntry.data.data),
    naclUtil.decodeBase64(keyEntry.data.nonce),
    naclUtil.decodeBase64(encryptedBy.pubkey.keys.encryptionKey),
    naclUtil.decodeBase64(account.privkey.keys.encryptionKey)
  );
  if (!keyBytes) {
    throw new Error("env key unwrap failed");
  }
  const open = nacl.secretbox.open(
    naclUtil.decodeBase64(blob.data.data),
    naclUtil.decodeBase64(blob.data.nonce),
    require("crypto").createHash("sha256").update(keyBytes).digest()
  );
  if (!open) {
    throw new Error("env blob decryption failed");
  }
  const env = JSON.parse(naclUtil.encodeUTF8(open));
  const value = env[entryKey] && env[entryKey].val;
  if (value !== expect) {
    throw new Error(
      `persisted ${entryKey} = ${JSON.stringify(value)}, want ${JSON.stringify(expect)}`
    );
  }
  console.log(
    `WRITE VERIFIED: ${entryKey} in ${composite} decrypts to the committed value`
  );
};

main().catch((err) => {
  console.error("WRITE VERIFY FAIL:", err.message);
  process.exit(1);
});
