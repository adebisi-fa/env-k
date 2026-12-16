package main

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
)

func TestDBFlagPrecedence(t *testing.T) {
	t.Setenv("DATABASE_HOST", "envhost")
	t.Setenv("DATABASE_PORT", "")
	t.Setenv("DATABASE_NAME", "envdb")
	t.Setenv("DATABASE_URI", "")
	t.Setenv("DATABASE_CREDENTIALS_JSON", "")
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	f := registerDBFlags(fs)
	if err := fs.Parse([]string{"-database-host", "flaghost", "-database-user", "flaguser"}); err != nil {
		t.Fatal(err)
	}
	raw, err := f.raw(fs)
	if err != nil {
		t.Fatal(err)
	}
	c, err := raw.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "flaghost" || c.Name != "envdb" || c.User != "flaguser" {
		t.Fatalf("resolved %+v", c)
	}
}

func TestDBURIFlagConflict(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	f := registerDBFlags(fs)
	if err := fs.Parse([]string{"-database-uri", "mysql://u:p@h/db", "-database-name", "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.raw(fs); err == nil {
		t.Fatal("URI plus components must error")
	}
}

func TestSMTPFlagValues(t *testing.T) {
	t.Setenv("SMTP_TRANSPORT_JSON", `{"host":"jsonhost","auth":{"user":"u","pass":"p"}}`)
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	f := registerSMTPFlags(fs)
	if err := fs.Parse([]string{"-smtp-host", "flaghost", "-smtp-secure"}); err != nil {
		t.Fatal(err)
	}
	v := f.values(fs)
	if !v.HostSet || v.Host != "flaghost" || !v.SecureSet || !v.Secure ||
		v.PortSet || v.UserSet || v.TransportJSON == "" {
		t.Fatalf("values %+v", v)
	}
}

func TestCheckEmailTokenValidRoute(t *testing.T) {
	route, ok := routes["CHECK_EMAIL_TOKEN_VALID"]
	if !ok || route.Handler == nil || route.Authenticated {
		t.Fatalf("CHECK_EMAIL_TOKEN_VALID route = %+v, ok=%v", route, ok)
	}
}

func TestNewRouteAuthFlags(t *testing.T) {
	for _, name := range []string{"UPDATE_TRUSTED_ROOT_PUBKEY"} {
		if r := routes[name]; r.Handler == nil || !r.Authenticated {
			t.Fatalf("%s route = %+v, want authenticated handler", name, r)
		}
	}
	for _, name := range []string{"FETCH_ENVKEY", "ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY"} {
		if r := routes[name]; r.Handler == nil || r.Authenticated {
			t.Fatalf("%s route = %+v, want unauthenticated handler", name, r)
		}
	}
	for _, name := range []string{"UPGRADE_SELF_HOSTED", "UPGRADE_SELF_HOSTED_FORCE_CLEAR"} {
		if r := routes[name]; r.Handler == nil || !r.Authenticated {
			t.Fatalf("%s route = %+v, want authenticated graph handler", name, r)
		}
	}
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "public/app/api/shared/src/api_handlers")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repo root not found")
		}
		dir = parent
	}
}

// tsRegisteredHandlers parses the shared/community/fetch apiAction registrations
// (type: Api.ActionType.X) into wire action names (envkey/api/<NAME> suffix).
func tsRegisteredHandlers(t *testing.T) map[string]string {
	t.Helper()
	root := findRepoRoot(t)
	actionTypePath := filepath.Join(root, "public/app/core/src/types/api/action_type.ts")
	raw, err := os.ReadFile(actionTypePath)
	if err != nil {
		t.Fatal(err)
	}
	enumRe := regexp.MustCompile(`(\w+)\s*=\s*"envkey/api/([^"]+)"`)
	enum := map[string]string{}
	for _, m := range enumRe.FindAllStringSubmatch(string(raw), -1) {
		enum[m[1]] = m[2]
	}
	dirs := []string{
		filepath.Join(root, "public/app/api/shared/src/api_handlers"),
		filepath.Join(root, "public/app/api/community/src/api_handlers"),
		filepath.Join(root, "public/app/api/shared/src/fetch_handlers"),
	}
	regRe := regexp.MustCompile(`type:\s*Api\.ActionType\.(\w+)`)
	out := map[string]string{}
	for _, dir := range dirs {
		files, err := filepath.Glob(filepath.Join(dir, "*.ts"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			body, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range regRe.FindAllStringSubmatch(string(body), -1) {
				name, ok := enum[m[1]]
				if !ok {
					t.Fatalf("%s: unknown ActionType constant %s", file, m[1])
				}
				out[name] = filepath.Base(file)
			}
		}
	}
	return out
}

func checkHandlerInventory(registered map[string]string, routeNames map[string]bool) (missing, unexpected []string) {
	for name := range registered {
		if !routeNames[name] {
			missing = append(missing, name)
		}
	}
	for name := range routeNames {
		if _, ok := registered[name]; !ok && name != "BULK_GRAPH_ACTION" {
			unexpected = append(unexpected, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(unexpected)
	return missing, unexpected
}

func TestHandlerInventoryParity(t *testing.T) {
	registered := tsRegisteredHandlers(t)
	routeNames := map[string]bool{}
	for name := range routes {
		routeNames[name] = true
	}
	for name := range graphActions {
		routeNames[name] = true
	}
	missing, unexpected := checkHandlerInventory(registered, routeNames)
	if len(missing) > 0 || len(unexpected) > 0 {
		t.Fatalf("handler inventory drift: missing from Go %v, unexpected in Go %v", missing, unexpected)
	}

	// The guard must catch a synthetic missing registration.
	copyRoutes := map[string]bool{}
	for k, v := range routeNames {
		if k != "CHECK_EMAIL_TOKEN_VALID" {
			copyRoutes[k] = v
		}
	}
	missing, _ = checkHandlerInventory(registered, copyRoutes)
	if len(missing) != 1 || missing[0] != "CHECK_EMAIL_TOKEN_VALID" {
		t.Fatalf("synthetic missing handler not detected: %v", missing)
	}
}
