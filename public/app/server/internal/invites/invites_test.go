package invites

import (
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/db"
)

func TestInviteUIBase(t *testing.T) {
	if got := inviteUIBase(&api.Env{UIBaseURL: "https://ui.example.com/ui/"}, "api.example.com"); got != "https://ui.example.com/ui" {
		t.Fatalf("UI_BASE_URL: %q", got)
	}
	// Unset derives the server's own /ui/ mount from the request host: the
	// emailed link must be this deployment, never upstream.
	if got := inviteUIBase(&api.Env{}, "api.example.com"); got != "https://api.example.com/ui" {
		t.Fatalf("derived: %q", got)
	}
	if got := inviteUIBase(nil, "api.example.com"); got != "https://api.example.com/ui" {
		t.Fatalf("nil env: %q", got)
	}
}

func TestInviterDisplayName(t *testing.T) {
	u := &db.Object{Body: map[string]any{
		"firstName": "Ada", "lastName": "Lovelace", "email": "ada@example.com"}}
	if got := inviterDisplayName(u); got != "Ada Lovelace" {
		t.Fatalf("name: %q", got)
	}
	emailOnly := &db.Object{Body: map[string]any{"email": "ada@example.com"}}
	if got := inviterDisplayName(emailOnly); got != "ada@example.com" {
		t.Fatalf("email fallback: %q", got)
	}
	if got := inviterDisplayName(nil); got != "" {
		t.Fatalf("nil: %q", got)
	}
}
