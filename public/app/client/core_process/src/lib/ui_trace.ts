// UI ↔ core-process request-trace recorder (task 4.2).
//
// Opt-in only: active when ENVK_UI_TRACE_FILE names a writable file. Every
// other code path is byte-for-byte unchanged, and the middleware/parser are
// not installed at all without the variable, so normal core-process behavior
// is untouched.
//
// Why this lives in the TS oracle: the recorded session must be the *real*
// desktop UI talking to the *frozen TS core process* — the oracle the Go port
// is measured against. A recorder in the Tauri bridge would skip JSON
// (de)serialization and the core's own merge/dispatch semantics; recording at
// the HTTP surface captures exactly what the Go server must serve.
//
// Serialization: while recording, /state and /action requests are handled one
// at a time (next request enters only after the previous response finishes).
// The real UI issues overlapping requests (e.g. GET /state racing
// REFRESH_SESSION); a sequential transcript is required for a deterministic
// replay, and the UI is semantically unaffected because it already awaits each
// response. This changes request scheduling only in recording mode.
//
// One JSON object per line:
//   {"seq":1,"kind":"http","at":<ms>,"request":{"method","url","headers":{"user-agent"},"body":<raw text>},
//    "response":{"status":<n>,"body":<parsed JSON or string>}}
//   {"seq":N,"kind":"ws","at":<ms>,"message":{...}}
//
// Scope: only /state and /action (the UI↔core state surface). /alive, /stop
// and the status-port routes are lifecycle surface owned by task 4.1 and are
// not part of the UI session transcript. WebSocket messages are informational
// (the UI does not need them for the recorded steps; task 4.3 owns WS).

import fs from "fs";
import { Express, NextFunction, Request, Response } from "express";

let traceFile: string | undefined;
let seq = 0;

const enabled = () => {
  const file = process.env.ENVK_UI_TRACE_FILE;
  return Boolean(file);
};

const isTracedPath = (req: Request) =>
  req.path == "/state" || req.path == "/action";

const writeLine = (entry: object) => {
  if (!traceFile) {
    return;
  }
  try {
    fs.appendFileSync(traceFile, JSON.stringify(entry) + "\n");
  } catch (err) {
    // A trace write must never fail a core-process request.
    console.error("ui trace write failed", err);
  }
};

const parseBody = (body: unknown) => {
  if (typeof body != "string") {
    return body;
  }
  try {
    return JSON.parse(body);
  } catch (err) {
    return body;
  }
};

// express.json `verify` hook: keeps the exact request bytes so replay can
// assert request bodies are byte-identical (the comparator contract).
export const traceBodyCapture = (
  req: Request,
  _res: Response,
  buf: Buffer
) => {
  if (enabled()) {
    (req as Request & { __traceRawBody?: string }).__traceRawBody =
      buf.toString("utf8");
  }
};

export const installTraceMiddleware = (app: Express) => {
  if (!enabled()) {
    return;
  }

  traceFile = process.env.ENVK_UI_TRACE_FILE!;
  seq = 0;
  fs.writeFileSync(traceFile, "");

  // Serialization gate: hold each traced request until the previous one has
  // finished writing its response.
  let tail: Promise<void> = Promise.resolve();
  app.use((req: Request, res: Response, next: NextFunction) => {
    if (!isTracedPath(req)) {
      return next();
    }
    const run = tail.then(
      () =>
        new Promise<void>((resolve) => {
          let done = false;
          const finish = () => {
            if (done) {
              return;
            }
            done = true;
            resolve();
          };
          res.on("finish", finish);
          res.on("close", finish);
          next();
        })
    );
    tail = run.catch(() => {});
  });

  // Capture middleware: records request bytes + the response express writes.
  app.use((req: Request, res: Response, next: NextFunction) => {
    if (!isTracedPath(req)) {
      return next();
    }

    const entrySeq = ++seq;
    const at = Date.now();
    const request = {
      method: req.method.toUpperCase(),
      url: req.originalUrl,
      headers: {
        "user-agent": req.headers["user-agent"] ?? "",
      },
      body: (req as Request & { __traceRawBody?: string }).__traceRawBody ?? "",
    };

    const send = res.send.bind(res);
    let recorded = false;
    res.send = (body?: any) => {
      if (!recorded) {
        recorded = true;
        writeLine({
          seq: entrySeq,
          kind: "http",
          at,
          request,
          response: {
            status: res.statusCode,
            body: parseBody(body),
          },
        });
      }
      return send(body);
    };

    next();
  });
};

// Informational WS capture; never part of the HTTP replay contract.
export const traceSocketMessage = (message: unknown) => {
  if (!enabled()) {
    return;
  }
  writeLine({
    seq: ++seq,
    kind: "ws",
    at: Date.now(),
    message: parseBody(
      typeof message == "string" ? message : JSON.stringify(message)
    ),
  });
};
