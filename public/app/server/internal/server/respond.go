package server

import (
	"encoding/json"
	"net/http"
)

const jsonContentType = "application/json; charset=utf-8"

// writeJSON sends a compact JSON body with the exact content-type Express uses.
// json.Marshal (not Encoder) so there is no trailing newline — Express res.send
// does not append one.
func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", jsonContentType)
	w.WriteHeader(status)
	w.Write(b)
}

type errorEnvelope struct {
	Type  string     `json:"type"`
	Error errorField `json:"error"`
}

type errorField struct {
	Name    string `json:"name"`
	Message string `json:"message"`
	Code    int    `json:"code"`
}

// writeError emits the server's error envelope: {type:"error",error:{name,message,code}}.
// The Node server also sends a `stack` field; it is a debug artifact a Go server
// cannot reproduce, so the parity oracle strips it and we omit it here.
func writeError(w http.ResponseWriter, code int, name, message string) {
	writeJSON(w, code, errorEnvelope{
		Type:  "error",
		Error: errorField{Name: name, Message: message, Code: code},
	})
}

// writeRaw sends a body with no content-type header, matching Express res.end()
// (used by GET /). Setting Content-Type to "" stops net/http from sniffing one.
func writeRaw(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "")
	w.WriteHeader(status)
	if body != "" {
		w.Write([]byte(body))
	}
}
