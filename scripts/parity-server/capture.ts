#!/usr/bin/env ts-node
/**
 * Server wire-protocol capture script (spike).
 *
 * Records a representative session against the TS server and outputs JSON fixtures.
 * Throwaway code — the goal is feasibility validation, not production.
 *
 * Usage:
 *   npx ts-node scripts/parity-server/capture.ts --port 3000 --out scripts/parity-server/fixtures/
 */

import * as fs from "fs";
import * as path from "path";
import * as http from "http";
import WebSocket from "ws";

interface Fixture {
  name: string;
  request: {
    method: string;
    path: string;
    headers: Record<string, string>;
    body?: any;
  };
  response: {
    status: number;
    headers: Record<string, string>;
    body: any;
    rawBody?: string; // exact bytes the server sent, for byte-for-byte replay
  };
}

// Transport-level headers a server sets per-connection; they differ between the
// real server and any replay and are not part of the wire protocol, so drop them
// from both captures so the parity diff stays clean.
const VOLATILE_HEADERS = new Set([
  "date",
  "connection",
  "keep-alive",
  "content-length",
  "transfer-encoding",
  // Express derives etag from a hash of the body; the value is an opaque
  // caching validator, not protocol, and a Go server won't reproduce it.
  "etag",
]);
function stableHeaders(h: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  // Sort keys: Go's net/http emits headers alphabetically, Node preserves wire
  // order, so sorting keeps the two captures byte-identical.
  for (const k of Object.keys(h).sort()) {
    const v = h[k];
    // An empty-valued header (Go sends `Content-Type: ` when suppressing a sniff)
    // is semantically the same as the header being absent (Express omits it).
    if (VOLATILE_HEADERS.has(k) || v === "" || v === null || v === undefined) continue;
    out[k] = v;
  }
  return out;
}

interface WsFixture {
  name: string;
  direction: "send" | "receive";
  message: any;
}

const args = process.argv.slice(2);
const port = args.includes("--port") ? parseInt(args[args.indexOf("--port") + 1]) : 3000;
const outDir = args.includes("--out") ? args[args.indexOf("--out") + 1] : "scripts/parity-server/fixtures/";

const fixtures: Fixture[] = [];
const wsFixtures: WsFixture[] = [];

// Normalize dynamic values (timestamps, UUIDs, tokens) to placeholders.
function normalize(obj: any): any {
  if (typeof obj === "string") {
    // ISO timestamps
    if (/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}/.test(obj)) return "<TIMESTAMP>";
    // UUIDs
    if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(obj)) return "<UUID>";
    // Base64 tokens (long strings)
    if (obj.length > 40 && /^[A-Za-z0-9+/=]+$/.test(obj)) return "<TOKEN>";
    return obj;
  }
  if (Array.isArray(obj)) return obj.map(normalize);
  if (obj && typeof obj === "object") {
    const out: any = {};
    for (const [k, v] of Object.entries(obj)) {
      // Node stack traces are a debug field, not protocol — a Go server can't
      // reproduce them, so drop them from the captured body.
      if (k === "stack" && typeof v === "string" && /\n\s+at\s/.test(v)) continue;
      out[k] = normalize(v);
    }
    return out;
  }
  return obj;
}

async function captureRequest(name: string, method: string, path: string, body?: any, headers: Record<string, string> = {}): Promise<void> {
  return new Promise((resolve, reject) => {
    const req = http.request(
      {
        hostname: "localhost",
        port,
        path,
        method,
        headers: { "content-type": "application/json", ...headers },
      },
      (res) => {
        let data = "";
        res.on("data", (chunk) => (data += chunk));
        res.on("end", () => {
          // NB: named resBody, NOT body — `body` is the request-body param and
          // must stay intact for the fixture's request side (shadowing it here
          // recorded the response body as the request body).
          let resBody: any = null;
          const contentType = res.headers["content-type"] || "";
          if (data && contentType.includes("application/json")) {
            try {
              resBody = JSON.parse(data);
            } catch {
              resBody = data; // fallback to raw text
            }
          } else if (data) {
            resBody = data; // non-JSON response
          }
          fixtures.push({
            name,
            request: { method, path, headers, body },
            response: {
              status: res.statusCode || 0,
              headers: stableHeaders(res.headers as Record<string, string>),
              body: resBody && typeof resBody === "object" ? normalize(resBody) : resBody,
              rawBody: data,
            },
          });
          resolve();
        });
      }
    );
    req.on("error", reject);
    if (body) req.write(JSON.stringify(body));
    req.end();
  });
}

async function captureWs(name: string, url: string, messages: any[]): Promise<void> {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(url);
    ws.on("open", () => {
      for (const msg of messages) {
        wsFixtures.push({ name, direction: "send", message: msg });
        ws.send(JSON.stringify(msg));
      }
    });
    ws.on("message", (data) => {
      wsFixtures.push({ name, direction: "receive", message: JSON.parse(data.toString()) });
    });
    ws.on("close", () => resolve());
    ws.on("error", reject);
    setTimeout(() => ws.close(), 2000);
  });
}

async function main() {
  console.log(`Capturing from localhost:${port}...`);

  // The actual API is action-based: POST /action with { type, ...payload }.
  // Capture a representative set of actions. These are placeholders — the real
  // capture will use actual action types from the API.
  await captureRequest("health", "GET", "/health");
  await captureRequest("db-health", "GET", "/db-health");
  await captureRequest("root", "GET", "/");
  
  // Action-based API calls (POST /action).
  // Action types are namespaced "envkey/api/<NAME>" (see core/src/types/api/action_type.ts).
  // NOTE: authenticated actions (FETCH_ENVS, etc.) need a valid meta.auth + payload to
  // produce real fixtures; these capture the unauthenticated error shapes for now.
  await captureRequest("action-fetch-envs", "POST", "/action", { type: "envkey/api/FETCH_ENVS" });
  await captureRequest("action-create-session", "POST", "/action", { type: "envkey/api/CREATE_SESSION", payload: { provider: "email", orgId: "x", userId: "y" }, meta: {} });
  await captureRequest("action-invalid", "POST", "/action", { type: "envkey/api/INVALID_ACTION" });
  await captureRequest("action-missing-type", "POST", "/action", {});

  // Non-action REST surface: the envkey fetch hot path (GET/HEAD /fetch) and the
  // unknown-route error fallback. Without a valid envkeyIdPart / signedSourceIp
  // these exercise the server's error shapes for that surface.
  await captureRequest("fetch-get", "GET", "/fetch");
  await captureRequest("fetch-head", "HEAD", "/fetch");
  await captureRequest("route-404", "GET", "/no-such-route");

  // WS capture (placeholder — the real capture will use actual WS messages).
  // Skip for now — the WS server is on a different port (SOCKET_PORT, default 3002).
  // await captureWs("ws-handshake", `ws://localhost:${port}/ws`, [
  //   { type: "auth", token: "test-token" },
  //   { type: "select-org", orgId: "test-org" },
  // ]);

  // Write fixtures.
  fs.mkdirSync(outDir, { recursive: true });
  fs.writeFileSync(path.join(outDir, "http.json"), JSON.stringify(normalize(fixtures), null, 2));
  fs.writeFileSync(path.join(outDir, "ws.json"), JSON.stringify(normalize(wsFixtures), null, 2));

  console.log(`Captured ${fixtures.length} HTTP fixtures and ${wsFixtures.length} WS fixtures to ${outDir}`);
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
