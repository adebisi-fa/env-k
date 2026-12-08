package graph

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// fixturePath finds the captured permitted-graph fixture (see
// scripts/parity-server/capture_graph.ts). It is dev data and gitignored, so the
// test skips when it is absent. Override with GRAPH_FIXTURE=/path/to/org.json.
func fixturePath(t *testing.T) string {
	if p := os.Getenv("GRAPH_FIXTURE"); p != "" {
		return p
	}
	matches, _ := filepath.Glob("../../../../../scripts/parity-server/fixtures-graph/*.json")
	if len(matches) == 0 {
		t.Skip("no permitted-graph fixture; run scripts/parity-server/capture_graph.ts")
	}
	return matches[0]
}

type capturedFixture struct {
	OrgID    string                    `json:"orgId"`
	OrgGraph map[string]map[string]any `json:"orgGraph"`
	Users    []struct {
		UserID string `json:"userId"`
		Cases  []struct {
			DeviceID     *string                   `json:"deviceId"`
			UserGraph    map[string]map[string]any `json:"userGraph"`
			ApiUserGraph map[string]map[string]any `json:"apiUserGraph"`
		} `json:"cases"`
	} `json:"users"`
}

// loadJSON decodes with UseNumber so numbers survive a Go round-trip byte-for-byte.
func loadJSON(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(v)
}

func loadFixture(t *testing.T) capturedFixture {
	t.Helper()
	raw, err := os.ReadFile(fixturePath(t))
	if err != nil {
		t.Fatal(err)
	}
	var f capturedFixture
	if err := loadJSON(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// rowColumnKeys are the columns the TS query spreads onto every object it returns;
// the fixture stores them inline, so they are split back out to mirror a real
// db.Object (body vs. columns).
var rowColumnKeys = map[string]bool{"pkey": true, "skey": true, "data": true,
	"createdAt": true, "updatedAt": true, "deletedAt": true, "orderIndex": true,
	"secondaryIndex": true, "tertiaryIndex": true}

func graphFromFixture(f capturedFixture) map[string]*db.Object {
	g := make(map[string]*db.Object, len(f.OrgGraph))
	for id, raw := range f.OrgGraph {
		body := make(map[string]any, len(raw))
		for k, v := range raw {
			if !rowColumnKeys[k] {
				body[k] = v
			}
		}
		num := func(k string) *int64 {
			if n, ok := raw[k].(json.Number); ok {
				if v, err := n.Int64(); err == nil {
					return &v
				}
			}
			return nil
		}
		str := func(k string) *string {
			if v, ok := raw[k].(string); ok {
				return &v
			}
			return nil
		}
		o := &db.Object{Body: body, Pkey: bodyStr2(raw, "pkey"), Skey: bodyStr2(raw, "skey"),
			DeletedAt: num("deletedAt"), OrderIndex: num("orderIndex"),
			SecondaryIndex: str("secondaryIndex"), TertiaryIndex: str("tertiaryIndex")}
		if v := num("createdAt"); v != nil {
			o.CreatedAt = *v
		}
		if v := num("updatedAt"); v != nil {
			o.UpdatedAt = *v
		}
		g[id] = o
	}
	return g
}

func bodyStr2(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func ctxFromFixture(t *testing.T, f capturedFixture) *Ctx {
	t.Helper()
	return NewCtx(graphFromFixture(f))
}

// typeIDs groups graph objects (either the Go result or a captured userGraph)
// into "type -> sorted ids", the shape the two sides are compared in.
func typeIDs(objs []*db.Object) map[string][]string {
	out := map[string][]string{}
	for _, o := range objs {
		t := bodyStr(o, "type")
		out[t] = append(out[t], bodyStr(o, "id"))
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

func capturedTypeIDs(userGraph map[string]map[string]any) map[string][]string {
	out := map[string][]string{}
	for id, body := range userGraph {
		t, _ := body["type"].(string)
		out[t] = append(out[t], id)
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

// TestPermittedObjectsMatchesCapturedFixture is the C3 parity gate: the same org
// graph the TS was given, and the object set the TS produced, per user and device.
func TestPermittedObjectsMatchesCapturedFixture(t *testing.T) {
	f := loadFixture(t)
	c := ctxFromFixture(t, f)

	for _, u := range f.Users {
		for _, tc := range u.Cases {
			name := fmt.Sprintf("%s/device=%v", u.UserID, tc.DeviceID)
			deviceID := ""
			if tc.DeviceID != nil {
				deviceID = *tc.DeviceID
			}
			got, want := typeIDs(c.PermittedObjects(u.UserID, deviceID)), capturedTypeIDs(tc.UserGraph)
			for typ, wantIDs := range want {
				gotIDs := got[typ]
				if len(gotIDs) != len(wantIDs) {
					t.Errorf("%s: %s = %d objects %v, want %d %v", name, typ,
						len(gotIDs), gotIDs, len(wantIDs), wantIDs)
					continue
				}
				for i := range wantIDs {
					if gotIDs[i] != wantIDs[i] {
						t.Errorf("%s: %s ids differ: got %v want %v", name, typ, gotIDs, wantIDs)
						break
					}
				}
			}
			for typ := range got {
				if _, ok := want[typ]; !ok {
					t.Errorf("%s: unexpected type %s (%d objects) — TS did not include it", name, typ, len(got[typ]))
				}
			}
		}
	}
}

// TestGetUserGraphMatchesCapturedFixture is the full C3 gate: same input graph,
// byte-for-byte the same field-whitelisted user graph the TS produced (numbers are
// compared as their JSON text, so int/float formatting can't cause a false diff).
func TestGetUserGraphMatchesCapturedFixture(t *testing.T) {
	f := loadFixture(t)
	g := graphFromFixture(f)

	for _, u := range f.Users {
		for _, tc := range u.Cases {
			deviceID := ""
			if tc.DeviceID != nil {
				deviceID = *tc.DeviceID
			}
			got := GetUserGraph(g, u.UserID, deviceID)
			name := fmt.Sprintf("%s/device=%v", u.UserID, tc.DeviceID)

			if len(got) != len(tc.UserGraph) {
				t.Errorf("%s: %d objects, want %d", name, len(got), len(tc.UserGraph))
			}
			reported := 0
			for id, want := range tc.UserGraph {
				gotBody, present := got[id]
				if !present {
					t.Errorf("%s: object %s (%v) missing from Go graph", name, id, want["type"])
					continue
				}
				gotJSON, err := json.Marshal(gotBody)
				if err != nil {
					t.Fatal(err)
				}
				wantJSON, err := json.Marshal(want)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(gotJSON, wantJSON) {
					if reported++; reported == 4 {
						t.Errorf("%s: further diffs suppressed", name)
						break
					}
					t.Errorf("%s: object %s differs\n got: %s\nwant: %s", name, id, gotJSON, wantJSON)
				}
			}
			for id := range got {
				if _, ok := tc.UserGraph[id]; !ok {
					t.Errorf("%s: Go produced unexpected object %s", name, id)
				}
			}
		}
	}
}

// TestGetApiUserGraphMatchesCapturedFixture covers the response payload builder:
// user graph + un-whitelisted org (with billingId) + the community license.
func TestGetApiUserGraphMatchesCapturedFixture(t *testing.T) {
	f := loadFixture(t)
	g := graphFromFixture(f)

	license := map[string]any{}
	raw, err := json.Marshal(auth.CommunityLicense("development"))
	if err != nil {
		t.Fatal(err)
	}
	if err := loadJSON(raw, &license); err != nil {
		t.Fatal(err)
	}

	for _, u := range f.Users {
		for _, tc := range u.Cases {
			deviceID := ""
			if tc.DeviceID != nil {
				deviceID = *tc.DeviceID
			}
			name := fmt.Sprintf("%s/device=%v", u.UserID, tc.DeviceID)
			got := GetApiUserGraph(g, f.OrgID, u.UserID, deviceID, license)
			if len(got) != len(tc.ApiUserGraph) {
				t.Errorf("%s: %d objects, want %d", name, len(got), len(tc.ApiUserGraph))
			}
			for id, want := range tc.ApiUserGraph {
				gotBody, present := got[id]
				if !present {
					t.Errorf("%s: object %s (%v) missing", name, id, want["type"])
					continue
				}
				gotJSON, wantJSON := mustJSON(t, gotBody), mustJSON(t, want)
				if !bytes.Equal(gotJSON, wantJSON) {
					t.Errorf("%s: object %s differs\n got: %s\nwant: %s", name, id, gotJSON, wantJSON)
				}
			}
			for id := range got {
				if _, ok := tc.ApiUserGraph[id]; !ok {
					t.Errorf("%s: Go produced unexpected object %s", name, id)
				}
			}
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
