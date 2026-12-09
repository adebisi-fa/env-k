package register

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// fixturePath finds the captured authenticated session (capture_auth.ts). Dev
// data, gitignored — the test skips when absent.
func fixturePath(t *testing.T) string {
	if p := os.Getenv("AUTH_FIXTURE"); p != "" {
		return p
	}
	matches, _ := filepath.Glob("../../../../../scripts/parity-server/fixtures-auth/*.json")
	if len(matches) == 0 {
		t.Skip("no authenticated-session fixture; run scripts/parity-server/capture_auth.ts")
	}
	return matches[0]
}

type exchange struct {
	Request struct {
		Type string `json:"type"`
	} `json:"request"`
	Response map[string]any `json:"response"`
}

// registerGraph returns the graph the TS server returned from a real community
// REGISTER.
func registerGraph(t *testing.T) map[string]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(fixturePath(t))
	if err != nil {
		t.Fatal(err)
	}
	var exchanges []exchange
	if err := json.Unmarshal(raw, &exchanges); err != nil {
		t.Fatal(err)
	}
	for _, e := range exchanges {
		if e.Request.Type != "envkey/api/REGISTER" {
			continue
		}
		body := e.Response
		if inner, ok := e.Response["body"].(map[string]any); ok {
			body = inner
		}
		rawGraph, ok := body["graph"].(map[string]any)
		if !ok {
			t.Fatal("fixture REGISTER response has no graph")
		}
		g := make(map[string]map[string]any, len(rawGraph))
		for id, o := range rawGraph {
			g[id] = o.(map[string]any)
		}
		return g
	}
	t.Fatal("fixture has no REGISTER exchange")
	return nil
}

type typeShape struct {
	count  int
	fields []string
}

// shape summarizes a graph as "type -> object count + union of field names".
func shape(g map[string]map[string]any) map[string]typeShape {
	out := map[string]typeShape{}
	fields := map[string]map[string]bool{}
	for _, o := range g {
		typ, _ := o["type"].(string)
		s := out[typ]
		s.count++
		if fields[typ] == nil {
			fields[typ] = map[string]bool{}
		}
		for k := range o {
			fields[typ][k] = true
		}
		out[typ] = s
	}
	for typ := range out {
		names := make([]string, 0, len(fields[typ]))
		for k := range fields[typ] {
			names = append(names, k)
		}
		sort.Strings(names)
		s := out[typ]
		s.fields = names
		out[typ] = s
	}
	return out
}

// TestSeedMatchesCapturedRegistration is the REGISTER parity gate: the TS server
// registered a real community org, and the Go seed must produce the same graph —
// same object types, same counts, same field set per type.
func TestSeedMatchesCapturedRegistration(t *testing.T) {
	want := shape(registerGraph(t))

	p := &Payload{HostType: "community", Provider: "email", Test: true}
	p.User.Email, p.User.FirstName, p.User.LastName = "Spike.Capture@example.com", "Spike", "Cap"
	p.Org.Name = "Spike Capture Org"
	p.Org.Settings = map[string]any{
		"auth":   map[string]any{"tokenExpirationMs": float64(2419200000)},
		"crypto": map[string]any{"requiresLockout": false, "requiresPassphrase": false},
	}
	signing := base64.StdEncoding.EncodeToString(make([]byte, 32))
	p.Device.Name = "spike-capture-device"
	p.Device.Pubkey = json.RawMessage(`{"keys":{"signingKey":"` + signing + `"}}`)
	p.Device.SignedTrustedRoot = json.RawMessage(`{"data":"AAA="}`)

	session, err := Seed(p, 1796000000000)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := session.Response(1796000000000, "test-tag", "development")
	if err != nil {
		t.Fatal(err)
	}
	got := shape(resp["graph"].(map[string]map[string]any))

	for typ, wantShape := range want {
		gotShape, ok := got[typ]
		if !ok {
			t.Errorf("type %q missing from the Go seed (TS has %d)", typ, wantShape.count)
			continue
		}
		if gotShape.count != wantShape.count {
			t.Errorf("%s: %d objects, want %d", typ, gotShape.count, wantShape.count)
		}
		if len(gotShape.fields) != len(wantShape.fields) {
			t.Errorf("%s fields: got %v, want %v", typ, gotShape.fields, wantShape.fields)
			continue
		}
		for i := range wantShape.fields {
			if gotShape.fields[i] != wantShape.fields[i] {
				t.Errorf("%s fields differ: got %v, want %v", typ, gotShape.fields, wantShape.fields)
				break
			}
		}
	}
	for typ := range got {
		if _, ok := want[typ]; !ok {
			t.Errorf("Go seed produced unexpected type %q", typ)
		}
	}
}
