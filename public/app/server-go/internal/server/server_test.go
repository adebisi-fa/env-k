package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// C0 gate: the static + error-fallback surface must match the TS server's captured
// fixtures (status, content-type presence/value, exact body).
func TestC0Surface(t *testing.T) {
	h := Handler()

	const actionErr = `{"type":"error","error":{"name":"Error","message":"No handler matched the API action type","code":404}}`
	const fetchErr = `{"type":"error","error":{"name":"Not found","message":"Not found","code":404}}`
	notFoundBody := "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>Error</title>\n</head>\n<body>\n<pre>Cannot GET /no-such-route</pre>\n</body>\n</html>\n"

	cases := []struct {
		name    string
		method  string
		path    string
		reqBody string
		status  int
		ctype   string // "" = must be absent/empty
		body    string
	}{
		{"health", "GET", "/health", "", 200, "application/json; charset=utf-8", `{"type":"success"}`},
		{"db-health", "GET", "/db-health", "", 200, "application/json; charset=utf-8", `{"type":"success"}`},
		{"root", "GET", "/", "", 200, "", "API OK"},
		{"action-missing-type", "POST", "/action", "{}", 404, "application/json; charset=utf-8", actionErr},
		{"action-invalid", "POST", "/action", `{"type":"bogus"}`, 404, "application/json; charset=utf-8", actionErr},
		{"fetch-get", "GET", "/fetch", "", 404, "application/json; charset=utf-8", fetchErr},
		{"fetch-head", "HEAD", "/fetch", "", 404, "", ""},
		{"route-404", "GET", "/no-such-route", "", 404, "text/html; charset=utf-8", notFoundBody},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body *strings.Reader
			if tc.reqBody != "" {
				body = strings.NewReader(tc.reqBody)
			} else {
				body = strings.NewReader("")
			}
			req := httptest.NewRequest(tc.method, tc.path, body)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Content-Type"); got != tc.ctype {
				t.Errorf("content-type = %q, want %q", got, tc.ctype)
			}
			if rec.Body.String() != tc.body {
				t.Errorf("body = %q, want %q", rec.Body.String(), tc.body)
			}
		})
	}
}

// The unknown-route fallback must also carry Express finalhandler's security headers.
func TestNotFoundSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/nope", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'" {
		t.Errorf("csp = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("nosniff = %q", got)
	}
}
