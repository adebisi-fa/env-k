// Server wire-protocol replay server (spike).
//
// Loads captured fixtures and echoes them byte-for-byte.
// Throwaway code — the goal is feasibility validation, not production.
//
// Usage:
//
//	go run main.go --fixtures ../fixtures/ --port 3001
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type Fixture struct {
	Name    string `json:"name"`
	Request struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
		Body    interface{}       `json:"body"`
	} `json:"request"`
	Response struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    interface{}       `json:"body"`
		RawBody string            `json:"rawBody"`
	} `json:"response"`
}

// routeKey builds a routing key. The action-based API posts every action to
// POST /action, so method+path alone collides; for /action we also key on the
// action type from the request body.
func routeKey(method, path string, body interface{}) string {
	if path == "/action" && method == "POST" {
		if m, ok := body.(map[string]interface{}); ok {
			if t, ok := m["type"].(string); ok && t != "" {
				return method + " " + path + " " + t
			}
		}
		return method + " " + path + " <no-type>"
	}
	return method + " " + path
}

func main() {
	fixturesDir := flag.String("fixtures", "../fixtures/", "directory containing http.json")
	port := flag.Int("port", 3001, "port to listen on")
	flag.Parse()

	// Load fixtures.
	data, err := os.ReadFile(filepath.Join(*fixturesDir, "http.json"))
	if err != nil {
		log.Fatalf("failed to read fixtures: %v", err)
	}
	var fixtures []Fixture
	if err := json.Unmarshal(data, &fixtures); err != nil {
		log.Fatalf("failed to parse fixtures: %v", err)
	}

	// Build a map: routing key -> fixture.
	routes := make(map[string]Fixture)
	for _, f := range fixtures {
		routes[routeKey(f.Request.Method, f.Request.Path, f.Request.Body)] = f
	}

	// HTTP server that echoes fixtures.
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var body interface{}
		if r.Body != nil {
			if raw, err := io.ReadAll(r.Body); err == nil && len(raw) > 0 {
				_ = json.Unmarshal(raw, &body)
			}
		}
		f, ok := routes[routeKey(r.Method, r.URL.Path, body)]
		if !ok {
			http.Error(w, "fixture not found", http.StatusNotFound)
			return
		}
		// Echo the exact captured bytes (byte-for-byte replay). Re-encoding the
		// parsed body would reorder keys (Go sorts map keys) and re-quote raw
		// text, so only fall back to it for fixtures without rawBody.
		out := f.Response.RawBody
		if out == "" {
			enc, err := json.Marshal(f.Response.Body)
			if err != nil {
				http.Error(w, "encode error", http.StatusInternalServerError)
				return
			}
			out = string(enc)
		}
		// Echo only headers Go's net/http does not manage itself. Hand-setting
		// Content-Length/Connection/Keep-Alive/Date makes the server drop the
		// body, so let Go own those.
		if _, hasCT := f.Response.Headers["content-type"]; !hasCT {
			// Fixture sent no Content-Type; suppress Go's sniffing (it would
			// otherwise add text/plain) so the replay matches byte-for-byte.
			w.Header()["Content-Type"] = []string{}
		}
		for k, v := range f.Response.Headers {
			switch strings.ToLower(k) {
			case "content-length", "date", "connection", "keep-alive", "transfer-encoding":
				continue
			}
			w.Header().Set(k, v)
		}
		w.WriteHeader(f.Response.Status)
		w.Write([]byte(out))
	})

	log.Printf("Replay server listening on :%d (%d fixtures loaded)", *port, len(fixtures))
	log.Fatal(http.ListenAndServe(fmt.Sprintf(":%d", *port), nil))
}