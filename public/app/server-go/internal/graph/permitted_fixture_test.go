package graph

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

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
	OrgGraph map[string]map[string]any `json:"orgGraph"`
	Users    []struct {
		UserID string `json:"userId"`
		Cases  []struct {
			DeviceID  *string                   `json:"deviceId"`
			UserGraph map[string]map[string]any `json:"userGraph"`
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

func ctxFromFixture(t *testing.T, f capturedFixture) *Ctx {
	t.Helper()
	g := make(map[string]*db.Object, len(f.OrgGraph))
	for id, body := range f.OrgGraph {
		o := &db.Object{Body: body}
		if n, ok := body["deletedAt"].(json.Number); ok {
			if v, err := n.Int64(); err == nil && v > 0 {
				o.DeletedAt = &v
			}
		}
		g[id] = o
	}
	return NewCtx(g)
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
