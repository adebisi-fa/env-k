package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type setHostCall struct {
	Type      string
	AccountID string
	HostURL   string
}

func setHostCore(t *testing.T, calls *[]setHostCall) *httptest.Server {
	t.Helper()
	state := map[string]any{
		"locked":           false,
		"defaultAccountId": "u1",
		"orgUserAccounts": map[string]any{
			"u1": map[string]any{"type": "clientUserAuth", "token": "t", "userId": "u1", "orgId": "o1",
				"orgName": "Alpha", "email": "alpha@test", "hostUrl": "old.example.com",
				"privkey": map[string]any{"keys": map[string]any{}}},
			"u2": map[string]any{"type": "clientUserAuth", "token": "t", "userId": "u2", "orgId": "o2",
				"orgName": "Beta", "email": "beta@test", "hostUrl": "old.example.com",
				"privkey": map[string]any{"keys": map[string]any{}}},
			"u3": map[string]any{"type": "clientUserAuth", "token": "t", "userId": "u3", "orgId": "o3",
				"orgName": "Gamma", "email": "gamma@test", "hostUrl": "keep.example.com",
				"privkey": map[string]any{"keys": map[string]any{}}},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alive":
			_, _ = w.Write([]byte(`{"cliVersion":"2.5.0"}`))
		case "/state":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(state)
		case "/action":
			var req struct {
				Action struct {
					Type    string `json:"type"`
					Payload struct {
						AccountID string `json:"accountId"`
						HostURL   string `json:"hostUrl"`
					} `json:"payload"`
				} `json:"action"`
				Context struct {
					AccountIDOrCLIKey string `json:"accountIdOrCliKey"`
				} `json:"context"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			*calls = append(*calls, setHostCall{Type: req.Action.Type,
				AccountID: req.Context.AccountIDOrCLIKey, HostURL: req.Action.Payload.HostURL})
			acct := state["orgUserAccounts"].(map[string]any)[req.Action.Payload.AccountID].(map[string]any)
			old := acct["hostUrl"]
			acct["hostUrl"] = req.Action.Payload.HostURL
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"resultAction": map[string]any{
					"type": "envkey/client/SET_ACCOUNT_HOST_SUCCESS",
					"payload": map[string]any{
						"accountId":  req.Action.Payload.AccountID,
						"orgName":    acct["orgName"],
						"oldHostUrl": old,
						"hostUrl":    req.Action.Payload.HostURL,
						"changed":    true,
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAccountsSetHostAllFrom(t *testing.T) {
	var calls []setHostCall
	srv := setHostCore(t, &calls)
	out, errOut, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"accounts", "set-host", "https://new.example.com", "--all", "--from", "old.example.com")
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want u1 and u2 only", calls)
	}
	for i, want := range []string{"u1", "u2"} {
		if calls[i].AccountID != want || calls[i].Type != "envkey/client/SET_ACCOUNT_HOST" ||
			calls[i].HostURL != "new.example.com" {
			t.Fatalf("call %d = %+v", i, calls[i])
		}
	}
	if !strings.Contains(out, "Alpha: old.example.com -> new.example.com") ||
		!strings.Contains(out, "Beta: old.example.com -> new.example.com") {
		t.Fatalf("output = %q", out)
	}
}

func TestAccountsSetHostJSONAndValidation(t *testing.T) {
	var calls []setHostCall
	srv := setHostCore(t, &calls)
	out, _, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"accounts", "set-host", "new.example.com", "--account", "alpha@test", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var parsed struct {
		OK      bool `json:"ok"`
		Updated []struct {
			UserID     string `json:"userId"`
			HostURL    string `json:"hostUrl"`
			OldHostURL string `json:"oldHostUrl"`
		} `json:"updated"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json output %q: %v", out, err)
	}
	if !parsed.OK || len(parsed.Updated) != 1 ||
		parsed.Updated[0].UserID != "u1" || parsed.Updated[0].HostURL != "new.example.com" {
		t.Fatalf("parsed = %+v (%q)", parsed, out)
	}

	if _, errOut, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"accounts", "set-host", "new.example.com", "--from", "old.example.com"); code == 0 ||
		!strings.Contains(errOut, "--from requires --all") {
		t.Fatalf("from without all: code=%d err=%q", code, errOut)
	}
	if _, errOut, code := runWithFakeCore(t, srv.URL, tempConfig(t),
		"accounts", "set-host", "http://new.example.com"); code == 0 ||
		!strings.Contains(errOut, "https") {
		t.Fatalf("http host accepted: code=%d err=%q", code, errOut)
	}
}
