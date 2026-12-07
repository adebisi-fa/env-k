package graph

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

func graphObj(id string, updatedAt int64, deletedAt *int64) *db.Object {
	return &db.Object{
		Pkey: "org-1|" + id, Skey: id,
		Body:      map[string]any{"id": id, "type": "app"},
		UpdatedAt: updatedAt, DeletedAt: deletedAt,
	}
}

func TestGetGraphTransactionItems(t *testing.T) {
	const now = 1796000000000
	deleted := int64(now)

	prev := map[string]*db.Object{
		"unchanged": graphObj("unchanged", now-1, nil),
		"changed":   graphObj("changed", now-1, nil),
		"dropped":   graphObj("dropped", now-1, nil),
	}
	next := map[string]*db.Object{
		"unchanged": graphObj("unchanged", now-1, nil),
		"changed":   graphObj("changed", now, nil),
		"created":   graphObj("created", now, nil),
		"deleted":   graphObj("deleted", now, &deleted),
	}

	items := GetGraphTransactionItems(prev, next, now)

	if len(items.Puts) != 2 {
		t.Errorf("puts = %d, want 2 (%v)", len(items.Puts), items.Puts)
	}
	for _, p := range items.Puts {
		if p.Skey != "changed" && p.Skey != "created" {
			t.Errorf("unexpected put %s", p.Skey)
		}
	}
	if len(items.SoftDeleteKeys) != 1 || items.SoftDeleteKeys[0].Skey != "deleted" {
		t.Errorf("soft deletes = %v, want [deleted]", items.SoftDeleteKeys)
	}

	// a delete wins over a put of the same id
	items = GetGraphTransactionItems(
		map[string]*db.Object{"x": graphObj("x", now-1, nil)},
		map[string]*db.Object{"x": graphObj("x", now, &deleted)}, now)
	if len(items.Puts) != 0 || len(items.SoftDeleteKeys) != 1 {
		t.Errorf("delete should win: puts %v soft deletes %v", items.Puts, items.SoftDeleteKeys)
	}
}

// TestOrgCountsMatchCapturedOrg checks the deviceLikeCount /
// activeUserOrInviteCount recomputation against the counts a real fresh org was
// registered with.
func TestOrgCountsMatchCapturedOrg(t *testing.T) {
	path := os.Getenv("AUTH_FIXTURE")
	if path == "" {
		path = "../../../../../scripts/parity-server/fixtures-auth/auth_session.json"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skip("no authenticated-session fixture; run scripts/parity-server/capture_auth.ts")
	}
	var exchanges []struct {
		Request struct {
			Type string `json:"type"`
		} `json:"request"`
		Response struct {
			Graph map[string]map[string]any `json:"graph"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &exchanges); err != nil {
		t.Fatal(err)
	}
	var g map[string]map[string]any
	for _, e := range exchanges {
		if e.Request.Type == "envkey/api/REGISTER" {
			g = e.Response.Graph
		}
	}
	if g == nil {
		t.Skip("fixture has no REGISTER graph")
	}

	graph := make(map[string]*db.Object, len(g))
	for id, o := range g {
		body := make(map[string]any, len(o))
		for k, v := range o {
			body[k] = v
		}
		graph[id] = &db.Object{Pkey: "p", Skey: id, Body: body}
	}

	org := GraphTypes(graph).Org()
	if org == nil {
		t.Fatal("no org in fixture")
	}
	const now = 1796000000000
	if got, want := NumActiveDeviceLike(graph, now), int(bodyInt(org, "deviceLikeCount")); got != want {
		t.Errorf("deviceLikeCount = %d, want %d", got, want)
	}
	if got, want := NumActiveOrInvitedUsers(graph, now), int(bodyInt(org, "activeUserOrInviteCount")); got != want {
		t.Errorf("activeUserOrInviteCount = %d, want %d", got, want)
	}
}
