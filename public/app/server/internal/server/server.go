package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/fetch"
	"github.com/envkey/envkey/public/app/server/internal/logs"
	"github.com/envkey/envkey/public/app/server/internal/socket"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

// DB is the server's database surface: the health ping plus one transaction per
// action (*sql.DB satisfies it).
type DB interface {
	PingContext(ctx context.Context) error
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// actionPrefix is the wire namespace of API actions ("envkey/api/REGISTER").
const actionPrefix = "envkey/api/"

// Handler builds the root HTTP handler. routes maps action types (without the
// envkey/api/ prefix) to their handlers. uiDist, when non-empty, is a
// directory holding the web UI bundle (index.html + hashed assets), served
// under /ui/ — the fork's single-host path (a minor breakaway from the TS
// server, which never served the UI). The bundle uses relative asset paths,
// so it works under this prefix without a rebuild.
func Handler(db DB, env *api.Env, routes map[string]api.Route, uiDist string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleOK)
	mux.HandleFunc("GET /db-health", handleDBHealth(db))
	mux.HandleFunc("GET /{$}", handleRoot)
	mux.HandleFunc("POST /action", handleAction(db, env, routes))
	mux.HandleFunc("GET /fetch", handleFetch(db, env))
	if uiDist != "" {
		mux.HandleFunc("GET /ui", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/ui/", http.StatusMovedPermanently)
		})
		mux.Handle("GET /ui/", uiHandler(uiDist))
	}
	// "/" is the least-specific pattern: it catches everything the routes above
	// don't, including method mismatches — matching Express's finalhandler 404
	// rather than net/http's default 405.
	mux.HandleFunc("/", handleNotFound)
	return mux
}

// uiHandler serves the static web UI bundle from dir under the /ui/ prefix,
// with SPA fallback: a request that matches no file serves index.html, because
// the UI is a single page and deep links must render the app, not a 404.
// index.html is never cached (it is the only unhashed file); hashed assets
// (index.js, *.woff2) cache for a week — the same split as deploy/web.
// http.Dir.Open sanitizes the path, so traversal attempts fall to the fallback.
func uiHandler(dir string) http.Handler {
	file := http.Dir(dir)
	fs := http.FileServer(file)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/ui")
		f, err := file.Open(name)
		if err != nil {
			// Application routes are extensionless; a missing path with a file
			// extension is a missing asset and must not fall back to HTML.
			if path.Ext(name) != "" {
				w.Header().Set("Cache-Control", "no-cache")
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		info, _ := f.Stat()
		f.Close()
		if info.IsDir() || name == "/index.html" || name == "/index.js" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		}
		r.URL.Path = name
		fs.ServeHTTP(w, r)
	})
}

// clientIP mirrors extractIpHost: the raw x-forwarded-for header when present,
// else the socket peer. The header is not split on commas, matching the TS.
func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		return fwd
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// requestHost is the Host header with a default port dropped, as extractIpHost
// cleans it (express req.host strips the port, which the tokens encode).
func requestHost(r *http.Request) string {
	host := r.Host
	if i := strings.LastIndex(host, ":"); i >= 0 {
		if port := host[i+1:]; port == "80" || port == "443" {
			return host[:i]
		}
	}
	return host
}

// handleOK serves the {"type":"success"} health endpoint.
func handleOK(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"type": "success"})
}

const dbHealthTimeout = 3 * time.Second

// dbErrorResult is the db-health failure shape (distinct from the action error
// envelope): {type:"error",error:true,errorStatus,errorReason:"dbError"}.
type dbErrorResult struct {
	Type        string `json:"type"`
	Error       bool   `json:"error"`
	ErrorStatus int    `json:"errorStatus"`
	ErrorReason string `json:"errorReason"`
}

// handleDBHealth pings the DB with a 3s timeout: 200 on success, 408 on timeout,
// 500 on any other error — matching the TS dbHealth handler.
func handleDBHealth(db DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), dbHealthTimeout)
		defer cancel()
		if err := db.PingContext(ctx); err == nil {
			writeJSON(w, http.StatusOK, map[string]string{"type": "success"})
			return
		}
		status := http.StatusInternalServerError
		if ctx.Err() == context.DeadlineExceeded {
			status = http.StatusRequestTimeout
		}
		writeJSON(w, status, dbErrorResult{Type: "error", Error: true, ErrorStatus: status, ErrorReason: "dbError"})
	}
}

// fallbackLogStatements logs non-graph actions (register, session, email
// verification): TS logs these via authAction entries with the org/actor taken
// from the auth context or the response body.
func fallbackLogStatements(c *api.Context, resp any, items db.ObjectTransactionItems) []db.SqlStatement {
	m, _ := resp.(map[string]any)
	orgID, actorID, deviceID := "", "", ""
	if c.Auth != nil {
		orgID, actorID, deviceID = c.OrgID(), c.UserID(), c.Auth.DeviceID()
	} else if m != nil {
		orgID, _ = m["orgId"].(string)
		actorID, _ = m["userId"].(string)
		deviceID, _ = m["deviceId"].(string)
	}
	loggable := c.Action.Meta.LoggableType
	if loggable == "" {
		loggable = "authAction"
	}
	respType := ""
	if m != nil {
		respType, _ = m["type"].(string)
	}
	return logs.Statements(logs.Params{
		C:             c,
		ActionType:    c.Action.Type,
		LoggableType:  loggable,
		LoggableType2: c.Action.Meta.LoggableType2,
		ResponseType:  respType,
		OrgID:         orgID,
		ActorID:       actorID,
		DeviceID:      deviceID,
		TargetIDs:     logs.ChangedIDs(items),
	})
}

// handleRoot serves the plain-text liveness body with no content-type (Express res.end).
func handleRoot(w http.ResponseWriter, r *http.Request) {
	writeRaw(w, http.StatusOK, "API OK")
}

// handleAction decodes the action envelope, runs the registered handler inside one
// transaction, and commits the handler's object-transaction items with it — the
// TS handler.ts flow, minus the log statements (later cluster).
func handleAction(pool DB, env *api.Env, routes map[string]api.Route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// express.json({ limit: "200mb" }) in the TS runtime
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 200<<20))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "Error", "request entity too large")
			return
		}
		var action api.Action
		if err := json.Unmarshal(body, &action); err != nil {
			// express.json rejects malformed bodies with 400 before routing
			writeError(w, http.StatusBadRequest, "Error", err.Error())
			return
		}

		route, ok := routes[strings.TrimPrefix(action.Type, actionPrefix)]
		if !ok {
			log.Printf("unrouted action: %s", action.Type)
			writeError(w, http.StatusNotFound, "Error", "No handler matched the API action type")
			return
		}

		tx, err := pool.BeginTx(r.Context(), nil)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error", "database unavailable")
			return
		}
		defer tx.Rollback()

		c := &api.Context{Ctx: r.Context(), Tx: tx, Action: &action,
			Now: time.Now().UnixMilli(), Env: env, Host: requestHost(r), RequestIP: clientIP(r),
			TransactionID: uid.New()}

		if route.Authenticated {
			authCtx, err := auth.Authenticate(r.Context(), tx, action.Meta.Auth,
				clientIP(r), c.Now, env.NodeEnv)
			if err != nil {
				var authErr *auth.ApiError
				if errors.As(err, &authErr) {
					writeError(w, authErr.Code, "Error", authErr.Message)
					return
				}
				writeError(w, http.StatusInternalServerError, "Error", err.Error())
				return
			}
			c.Auth = authCtx
		}

		resp, items, err := route.Handler(c)
		if err != nil {
			var apiErr *api.Error
			if errors.As(err, &apiErr) {
				writeError(w, apiErr.Status, apiErr.Name, apiErr.Message)
				return
			}
			writeError(w, http.StatusInternalServerError, "Error", err.Error())
			return
		}

		if len(c.LogStatements) == 0 {
			// GET_SESSION's 304 is polled; the TS writes no log for it
			if m, _ := resp.(map[string]any); m["type"] != "notModified" {
				c.LogStatements = fallbackLogStatements(c, resp, items)
			}
		}
		stmts, err := db.ObjectTransactionStatements(items, c.Now)
		if err == nil {
			err = db.ExecuteTransactionStatements(c.Ctx, tx, stmts)
		}
		var updatedEnvkeys []string
		for _, put := range items.Puts {
			if t, _ := put.Body["type"].(string); t == "generatedEnvkey" {
				if id, ok := put.Body["id"].(string); ok {
					updatedEnvkeys = append(updatedEnvkeys, id)
				}
			}
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error", err.Error())
			return
		}
		// logs are best-effort and must not fail a committed action: the TS
		// writes them on a separate connection after the main commit. An
		// over-long X-Forwarded-For, for example, must not 500 the request.
		if len(c.LogStatements) > 0 {
			writeLogs := func() error {
				logTx, err := pool.BeginTx(c.Ctx, nil)
				if err != nil {
					return err
				}
				defer logTx.Rollback()
				if err := db.ExecuteTransactionStatements(c.Ctx, logTx, c.LogStatements); err != nil {
					return err
				}
				return logTx.Commit()
			}
			if err := writeLogs(); err != nil {
				log.Printf("log write failed for transaction %s: %v", c.TransactionID, err)
			}
		}
		if c.Auth != nil {
			skipDevice := c.Auth.DeviceID()
			socket.BroadcastOrg(c.OrgID(), c.SocketActionTypes, c.UserID(), skipDevice,
				c.SocketUserIDs, nil)
			socket.BroadcastEnvkeys(c.OrgID(), updatedEnvkeys)
		}
		if c.SocketClear != nil {
			switch {
			case c.SocketClear.DeviceID != "":
				socket.ClearDevice(c.SocketClear.OrgID, c.SocketClear.UserID, c.SocketClear.DeviceID)
			case c.SocketClear.UserID != "":
				socket.ClearUser(c.SocketClear.OrgID, c.SocketClear.UserID)
			default:
				socket.ClearOrg(c.SocketClear.OrgID)
			}
		}
		status := http.StatusOK
		if c.Status != 0 {
			status = c.Status
		}
		writeJSON(w, status, resp)

		// transactional emails: after the response, like TS postUpdateActions
		// (fire-and-forget, best-effort). A slow or hung relay must never delay
		// or abort the client's reply, and a panic here must not kill the server.
		for _, fn := range c.PostCommit {
			runQuiet(fn)
		}
	}
}

// runQuiet runs one best-effort post-commit action, logging panics instead of
// aborting the request.
func runQuiet(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("post-commit action panicked: %v", r)
		}
	}()
	fn()
}

// handleFetch serves GET/HEAD /fetch: the envkey bearer read path. Mirrors the
// TS fetch route + FETCH_ENVKEY handler for the non-block paths.
func handleFetch(database DB, env *api.Env) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		isHead := r.Method == http.MethodHead
		notFound := func(handlerLevel bool) {
			if isHead {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if handlerLevel {
				// fetcher's ApiError("not found", 404): name "Error"
				writeError(w, http.StatusNotFound, "Error", "not found")
				return
			}
			writeError(w, http.StatusNotFound, "Not found", "Not found")
		}
		envkeyIDPart := r.URL.Query().Get("envkeyIdPart")
		if envkeyIDPart == "" || strings.Contains(envkeyIDPart, "-") {
			notFound(false)
			return
		}
		ip := clientIP(r)
		// failover proxies sign the real source IP; HEAD always requires it
		if signed := r.URL.Query().Get("signedSourceIp"); signed != "" {
			if env.FailoverSigningPubkey == "" {
				writeJSON(w, http.StatusInternalServerError,
					map[string]any{"message": "Server misconfigured or unsupported for failover"})
				return
			}
			msg, ok := crypto.Open(signed, env.FailoverSigningPubkey)
			if !ok {
				writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Bad request"})
				return
			}
			ip = string(msg)
		} else if isHead {
			writeJSON(w, http.StatusBadRequest, map[string]any{"message": "Bad request"})
			return
		}
		ctx := r.Context()
		generatedEnvkey, err := db.GetDBBySecondaryIndex(ctx, database, envkeyIDPart, nil, "")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error", err.Error())
			return
		}
		if generatedEnvkey == nil || generatedEnvkey.DeletedAt != nil ||
			bodyStrOf(generatedEnvkey, "envkeyIdPartHash") != crypto.Sha256(envkeyIDPart) {
			notFound(true)
			return
		}
		if ips := anyStrings(generatedEnvkey.Body["allowedIps"]); ips != nil &&
			!auth.IPMatchesAny(ip, ips) {
			notFound(true)
			return
		}
		keys, err := db.Query(ctx, database, db.QueryParams{Pkey: []string{"envkey|" + envkeyIDPart}})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error", err.Error())
			return
		}
		orgID := generatedEnvkey.Pkey
		scopes := make([]string, 0, len(keys))
		seen := map[string]bool{}
		for i := range keys {
			envParentID := bodyStrOf(&keys[i], "blockId")
			if envParentID == "" {
				envParentID = bodyStrOf(&keys[i], "envParentId")
			}
			scope := "env|" + envParentID + "|" + bodyStrOf(&keys[i], "environmentId") + "|env"
			if !seen[scope] {
				seen[scope] = true
				scopes = append(scopes, scope)
			}
		}
		var blobs []db.Object
		if len(scopes) > 0 {
			blobs, err = db.Query(ctx, database, db.QueryParams{
				Pkey: []string{"encryptedBlobs|" + orgID}, Scope: scopes})
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Error", err.Error())
				return
			}
		}
		byComposite := map[string]*db.Object{}
		for i := range blobs {
			byComposite[fetch.Composite(&blobs[i])] = &blobs[i]
		}
		replacements, err := db.Query(ctx, database, db.QueryParams{
			Pkey: []string{orgID}, Scope: []string{"g|rootPubkeyReplacement|"},
			SortBy: "createdAt"})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Error", err.Error())
			return
		}
		response := fetch.Response(generatedEnvkey, keys, byComposite, replacements)
		clientName := r.URL.Query().Get("clientName")
		clientVersion := r.URL.Query().Get("clientVersion")
		fetchServiceVersion := r.URL.Query().Get("fetchServiceVersion")
		if isHead {
			w.WriteHeader(http.StatusOK)
		} else {
			writeJSON(w, http.StatusOK, response)
		}
		// TS answers first and commits fetch logs fire-and-forget
		go logEnvkeyFetch(database, generatedEnvkey, keys, clientName,
			clientVersion, fetchServiceVersion, ip)
	}
}

func bodyStrOf(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

// anyStrings flattens a JSON string array (allowedIps round-trips as []any).
func anyStrings(v any) []string {
	list, ok := v.([]any)
	if !ok {
		if ss, ok := v.([]string); ok {
			return ss
		}
		return nil
	}
	out := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// logEnvkeyFetch writes the fetchEnvkeyAction log row (fetch_handlers/fetch.ts
// getTargetIds + getHandlerContext): targets are app/keyable/envkey, block ids
// and the per-key environment ids (background targets land in the same table).
func logEnvkeyFetch(database DB, generatedEnvkey *db.Object, keys []db.Object,
	clientName, clientVersion, fetchServiceVersion, ip string) {
	orgID := generatedEnvkey.Pkey
	bodyStr := func(o *db.Object, k string) string {
		if o == nil {
			return ""
		}
		v, _ := o.Body[k].(string)
		return v
	}
	appID := bodyStr(generatedEnvkey, "appId")
	keyableParentID := bodyStr(generatedEnvkey, "keyableParentId")
	envkeyID := bodyStr(generatedEnvkey, "id")
	actorID, deviceID := keyableParentID, ""
	if bodyStr(generatedEnvkey, "keyableParentType") == "localKey" {
		actorID = bodyStr(generatedEnvkey, "userId")
		deviceID = bodyStr(generatedEnvkey, "deviceId")
	}
	seen := map[string]bool{}
	var targets []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			targets = append(targets, id)
		}
	}
	add(appID)
	add(keyableParentID)
	add(envkeyID)
	for i := range keys {
		key := &keys[i]
		add(bodyStr(key, "blockId"))
		add(bodyStr(key, "environmentId"))
		if userID := bodyStr(key, "userId"); userID != "" {
			if blockID := bodyStr(key, "blockId"); blockID != "" {
				add(blockID + "|" + userID)
			} else {
				add(appID + "|" + userID)
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	action := &api.Action{Type: "envkey/api/FETCH_ENVKEY"}
	action.Meta.Client.ClientName = clientName
	action.Meta.Client.ClientVersion = clientVersion
	c := &api.Context{Ctx: ctx, Tx: tx, Action: action, Now: time.Now().UnixMilli(),
		RequestIP: ip, TransactionID: uid.New()}
	version := 0
	if fetchServiceVersion != "" {
		version, _ = strconv.Atoi(fetchServiceVersion)
	}
	stmts := logs.Statements(logs.Params{
		C: c, ActionType: "envkey/api/FETCH_ENVKEY",
		LoggableType: "fetchEnvkeyAction", ResponseType: "fetchResult",
		OrgID: orgID, ActorID: actorID, DeviceID: deviceID, TargetIDs: targets,
		Extra: map[string]any{"generatedEnvkeyId": envkeyID, "fetchServiceVersion": version},
	})
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err == nil {
		tx.Commit()
	}
}

// handleNotFound reproduces Express finalhandler's 404 page byte-for-byte.
func handleNotFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	io.WriteString(w, notFoundHTML(r.Method, r.URL.Path))
}

func notFoundHTML(method, path string) string {
	return "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>Error</title>\n</head>\n<body>\n<pre>Cannot " +
		html.EscapeString(method) + " " + html.EscapeString(path) + "</pre>\n</body>\n</html>\n"
}
