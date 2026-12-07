#!/usr/bin/env node
// Task 4.3 live WS evidence helper for the desktop Go-sidecar session.
//
// Two modes, both authenticate to the core process with the sandbox device's
// UA token (the same algorithm as the UI):
//
//   --probe-out FILE --seconds N   connect to ws://127.0.0.1:19048 and append
//                                  one summary line per pushed frame
//                                  (type, diff count, diff paths only)
//   --change                       send UPDATE_ENTRY_VAL + COMMIT_ENVS as a
//                                  `cli` client, so the Go core broadcasts the
//                                  final diffs to the open UI (server.ts
//                                  shouldSendSocketUpdate)
//
// Nothing here prints tokens, key material or env values; probe lines carry
// message types and JSON-patch paths only.

const fs = require("fs");
const path = require("path");
const WebSocket = require("ws");

const { loadDeviceState, encryptedAuthToken } = require("./lib/device_state");

const arg = (args, flag) => {
  const i = args.indexOf(flag);
  return i >= 0 ? args[i + 1] : undefined;
};

const homeDir = arg(process.argv.slice(2), "--home");
if (!homeDir) {
  console.error("--home DIR is required");
  process.exit(2);
}

const device = loadDeviceState(homeDir);
const ua = `EnvKey-Client|envk|${encryptedAuthToken(device.auth)}`;
const CORE = "http://127.0.0.1:19047";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const postAction = async (action, clientName) => {
  const res = await fetch(`${CORE}/action`, {
    method: "POST",
    headers: { "User-Agent": ua, "Content-Type": "application/json" },
    body: JSON.stringify({
      action,
      context: {
        client: { clientName, clientVersion: "4.3-evidence" },
        accountIdOrCliKey: accountId,
        clientId: "task-4.3-ws-client",
      },
      returnFullState: false,
    }),
  });
  const body = await res.json();
  return {
    action: action.type,
    status: res.status,
    success: body.success,
    diffs: Array.isArray(body.diffs) ? body.diffs.length : null,
  };
};

// The recorded session IDs (synthetic parity state) are the session's state:
// env parent + Staging env + account. Read them from the committed trace so
// the helper cannot drift from the fixture.
const trace = fs
  .readFileSync(path.join(__dirname, "fixtures", "http-trace.jsonl"), "utf8")
  .trim()
  .split("\n")
  .map(JSON.parse);
const step8 = trace.find((row) => row.step >= 8 && row.requestBody);
if (!step8) {
  console.error("committed trace has no step 8 request");
  process.exit(2);
}
const body8 = JSON.parse(step8.requestBody);
const payload8 = body8.action.payload;
const accountId = body8.context.accountIdOrCliKey;

const main = async () => {
  const args = process.argv.slice(2);
  const probeOut = arg(args, "--probe-out");

  if (probeOut) {
    const seconds = Number(arg(args, "--seconds") || 20);
    const lines = [];
    const socket = new WebSocket("ws://127.0.0.1:19048", {
      headers: { "User-Agent": ua },
    });
    const done = new Promise((resolve) => {
      socket.on("message", (raw) => {
        let msg;
        try {
          msg = JSON.parse(raw.toString());
        } catch (err) {
          lines.push({ type: "<unparseable>" });
          return;
        }
        const paths = Array.isArray(msg.diffs)
          ? [...new Set(msg.diffs.map((op) => String(op.path).split("/")[1]))]
          : [];
        lines.push({
          type: msg.type,
          diffs: Array.isArray(msg.diffs) ? msg.diffs.length : undefined,
          roots: paths,
          hasEnvs: paths.includes("envs"),
        });
        fs.writeFileSync(probeOut, lines.map((l) => JSON.stringify(l)).join("\n") + "\n");
        if (msg.type === "closing") {
          resolve();
        }
      });
      socket.on("open", () => console.log("PROBE connected"));
      socket.on("error", (err) => {
        console.error("PROBE error:", err.message);
        resolve();
      });
      socket.on("close", resolve);
      setTimeout(() => {
        try {
          socket.close();
        } catch (err) {}
        resolve();
      }, seconds * 1000);
    });
    await done;
    console.log(`PROBE frames: ${lines.length}`);
    return;
  }

  // External change: the UI is open and has FETCH_ENVS state; this write and
  // commit must reach it only through the WS diffs push.
  const update = await postAction(
    {
      type: "envkey/client/UPDATE_ENTRY_VAL",
      payload: {
        envParentId: payload8.envParentId,
        environmentId: payload8.environmentId,
        entryKey: "PARITY_KEY2",
        update: { val: "parity-value-2-ws-push" },
      },
    },
    "cli"
  );
  await sleep(300);
  const commit = await postAction(
    { type: "envkey/client/COMMIT_ENVS", payload: { message: "ws-push commit" } },
    "cli"
  );
  console.log(JSON.stringify({ update, commit }, null, 1));
  if (!update.success || !commit.success) {
    process.exit(1);
  }
};

main().catch((err) => {
  console.error(err.stack || err.message);
  process.exit(1);
});
