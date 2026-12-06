package cmd

import (
	"testing"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
)

func auth(id, email, org, token string) coreproc.Auth {
	return coreproc.Auth{
		Type: "clientUserAuth", UserID: id, Email: email, OrgName: org,
		Token: token, Privkey: []byte(`{"keys":{}}`),
	}
}

func stateWith(accounts ...coreproc.Auth) *coreproc.State {
	m := map[string]coreproc.Auth{}
	for _, a := range accounts {
		m[a.UserID] = a
	}
	return &coreproc.State{OrgUserAccounts: m}
}

func TestSelectAccountOrder(t *testing.T) {
	signed := auth("u1", "a@example.com", "Org One", "token")
	signed2 := auth("u2", "b@example.com", "Org Two", "token")
	unsigned := auth("u3", "c@example.com", "Org Three", "")

	// defaultAccountId wins over signed-in count.
	st := stateWith(signed, signed2, unsigned)
	st.DefaultAccountID = "u3"
	got, err := selectAccount(st, "", "")
	if err != nil || got.UserID != "u3" {
		t.Fatalf("default: got %+v err %v", got, err)
	}

	// the only signed-in account.
	st = stateWith(unsigned, signed)
	got, err = selectAccount(st, "", "")
	if err != nil || got.UserID != "u1" {
		t.Fatalf("only signed in: got %+v err %v", got, err)
	}

	// the only account, even when signed out.
	st = stateWith(unsigned)
	got, err = selectAccount(st, "", "")
	if err != nil || got.UserID != "u3" {
		t.Fatalf("only account: got %+v err %v", got, err)
	}

	// multiple signed-in accounts require --account.
	st = stateWith(signed, signed2)
	if _, err = selectAccount(st, "", ""); err == nil {
		t.Fatal("expected multiple-account error")
	}

	// --account email is case-insensitive; --org disambiguates duplicates.
	dupA := auth("u4", "dup@example.com", "Org A", "token")
	dupB := auth("u5", "dup@example.com", "Org B", "token")
	st = stateWith(dupA, dupB)
	got, err = selectAccount(st, "DUP@example.com", "Org B")
	if err != nil || got.UserID != "u5" {
		t.Fatalf("org disambiguation: got %+v err %v", got, err)
	}
	if _, err = selectAccount(st, "dup@example.com", ""); err == nil {
		t.Fatal("expected ambiguous-email error")
	}

	// no accounts.
	if _, err = selectAccount(stateWith(), "", ""); err == nil {
		t.Fatal("expected no-accounts error")
	}
}
