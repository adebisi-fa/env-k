package server

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
)

// Handler builds the root HTTP handler. C0 scaffold: the static + error-fallback
// surface only. Action handlers register into the dispatch map in later clusters.
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleOK)
	mux.HandleFunc("GET /db-health", handleOK)
	mux.HandleFunc("GET /{$}", handleRoot)
	mux.HandleFunc("/action", handleAction)
	mux.HandleFunc("/fetch", handleFetch)
	// "/" is the least-specific pattern: it catches everything the routes above
	// don't, including method mismatches — matching Express's finalhandler 404
	// rather than net/http's default 405.
	mux.HandleFunc("/", handleNotFound)
	return mux
}

// handleOK serves the {"type":"success"} health endpoints. db-health does a real
// DB ping in a later cluster; the C0 scaffold returns success.
func handleOK(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"type": "success"})
}

// handleRoot serves the plain-text liveness body with no content-type (Express res.end).
func handleRoot(w http.ResponseWriter, r *http.Request) {
	writeRaw(w, http.StatusOK, "API OK")
}

// actionHandler is a registered API action, invoked with the parsed payload.
type actionHandler func(w http.ResponseWriter, r *http.Request, payload map[string]any)

// actions is the action-type dispatch registry. Empty in the C0 scaffold, so every
// action falls through to the "No handler matched" 404.
var actions = map[string]actionHandler{}

func handleAction(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	actionType, _ := payload["type"].(string)
	if h, ok := actions[actionType]; ok {
		h(w, r, payload)
		return
	}
	writeError(w, http.StatusNotFound, "Error", "No handler matched the API action type")
}

func handleFetch(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		// HEAD /fetch: bare 404, no body, no content-type (matches the TS server).
		w.WriteHeader(http.StatusNotFound)
		return
	}
	// The real fetch hot path lands in a later cluster; without an envkeyIdPart
	// the TS server 404s with this envelope.
	writeError(w, http.StatusNotFound, "Not found", "Not found")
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
