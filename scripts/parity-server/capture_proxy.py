import http.server, ssl, urllib.request, urllib.error, json, os, sys, subprocess

# TLS capture proxy for diffing the real client against the TS oracle and the Go
# server: run one test through it twice (TARGET=http://127.0.0.1:3014 vs
# http://127.0.0.1:3111, LOG=proxy-ts.log / proxy-go.log) and compare the REQ/RESP
# lines. The Host header must stay the proxy's own host:port, because invite and
# device-grant tokens embed it. Certificates: any mkcert pair for the domain.
TARGET = os.environ.get("TARGET", "http://127.0.0.1:3014")
LOG_PATH = os.environ.get("LOG", "/tmp/opencode/proxy-bodies.log")
LOG = open(LOG_PATH, "a", buffering=1)
LAST_ORG = {"id": ""}
import threading
DUMP_LOCK = threading.Lock()
INTEREST = {"envkey/api/UPDATE_ENVS", "envkey/api/CREATE_INVITE",
            "envkey/api/ACCEPT_INVITE", "envkey/api/UPDATE_USER_ROLE",
            "envkey/api/LOAD_INVITE", "envkey/api/FETCH_ENVS"}

class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def _forward(self, method):
        n = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(n) if n else None
        if body and self.path == "/action":
            try:
                a = json.loads(body)
                t = a.get("type")
                if t == "envkey/api/BULK_GRAPH_ACTION":
                    LOG.write(f"REQ BULK raw={body.decode(errors='replace')[:1500]}\n")
                    for sub in (a.get("payload") or []):
                        if sub.get("type") in INTEREST:
                            LOG.write(f"REQ {sub.get('type')} (bulk) bytes={len(body)} body={json.dumps(sub)}\n")
                if t in INTEREST:
                    LOG.write(f"REQ {t} bytes={len(body)} body={body.decode(errors='replace')}\n")
            except Exception as e:
                LOG.write(f"parse-err {e}\n")
        req = urllib.request.Request(TARGET + self.path, data=body, method=method)
        for k, v in self.headers.items():
            if k.lower() not in ("host", "content-length", "connection", "accept-encoding"):
                req.add_header(k, v)
        req.add_header("Host", "localdev-community.envkey.com:2997")
        req_type = None
        if body and self.path == "/action":
            try:
                req_type = json.loads(body).get("type")
            except Exception:
                pass
        try:
            r = urllib.request.urlopen(req)
            status, data, hdrs = r.status, r.read(), r.headers
        except urllib.error.HTTPError as e:
            status, data, hdrs = e.code, e.read(), e.headers
        except (urllib.error.URLError, OSError) as e:
            LOG.write(f"UPSTREAM-ERR {method} {self.path} {e}\n")
            data = json.dumps({"error": str(e)}).encode()
            self.send_response(502)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return
        if req_type in INTEREST or req_type == "envkey/api/BULK_GRAPH_ACTION":
            try:
                resp = json.loads(data)
                kinds = []
                payload = resp.get("payload") or resp
                if isinstance(payload, dict):
                    # mid-run DB snapshot: which rows back this response?
                    if os.environ.get("DUMP") == "1" and isinstance(payload.get("envs"), dict):
                        org = payload.get("orgId") or LAST_ORG["id"]
                        if payload.get("orgId"):
                            LAST_ORG["id"] = payload["orgId"]
                        ek = (payload.get("envs") or {}).get("keys") or {}
                        if org:
                            q = ("SELECT pkey, skey, JSON_EXTRACT(body,'$.encryptedById'), FROM_UNIXTIME(createdAt/1000) FROM objects WHERE pkey LIKE 'encryptedKeys|%s%%'"
                                 % org)
                            try:
                              with DUMP_LOCK:
                                out = subprocess.run(["docker","exec","envkey_community_mysql8",
                                    "mysql","-u","root","envkey_development_community","-N","-e",q],
                                    capture_output=True, text=True, timeout=10).stdout
                                LOG.write(f"DUMP before {req_type} org={org} envs.keys={len(ek)} rows:\n{out}")
                            except Exception as e:
                                LOG.write(f"DUMP-ERR {e}\n")
                    if "envs" in payload:
                        ek = (payload.get("envs") or {}).get("keys") or {}
                        kinds.append("envs.keys=%d" % len(ek))
                        if req_type == "envkey/api/LOAD_INVITE" and ek:
                            kinds.append("EK=" + ",".join(list(ek.keys())[:4]))
                        kinds.append("envs.blobs=%d" % len((payload.get("envs") or {}).get("blobs") or {}))
                    if "changesets" in payload:
                        kinds.append("cs.keys=%d" % len((payload.get("changesets") or {}).get("keys") or {}))
                    if "type" in payload:
                        kinds.append("respType=%s" % payload.get("type"))
                LOG.write(f"RESP {req_type} status={status} bytes={len(data)} {' '.join(kinds)}\n")
            except Exception as e:
                LOG.write(f"RESP {req_type} status={status} bytes={len(data)} parse-err={e}\n")
        self.send_response(status)
        for k, v in hdrs.items():
            if k.lower() not in ("transfer-encoding", "connection", "content-length"):
                self.send_header(k, v)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if method != "HEAD":
            self.wfile.write(data)
    def do_GET(self): self._forward("GET")
    def do_HEAD(self): self._forward("HEAD")
    def do_POST(self): self._forward("POST")
    def do_PUT(self): self._forward("PUT")
    def do_DELETE(self): self._forward("DELETE")
    def log_message(self, *a): pass

httpd = http.server.ThreadingHTTPServer(("0.0.0.0", 2997), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain("/tmp/opencode/nginx-go/certs/localhost.pem", "/tmp/opencode/nginx-go/certs/localhost-key.pem")
httpd.socket = ctx.wrap_socket(httpd.socket, server_side=True)
print("listening", TARGET, flush=True)
httpd.serve_forever()
