package coreproc

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/nacl/secretbox"
)

const fixtureAuth = "fixtureauth0123456789ab"

func openToken(t *testing.T, auth, token string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	var env tokenEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("token JSON: %v", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil || len(nonce) != 24 {
		t.Fatalf("nonce decode: %v (len %d)", err, len(nonce))
	}
	data, err := base64.StdEncoding.DecodeString(env.Data)
	if err != nil {
		t.Fatalf("data decode: %v", err)
	}
	var n [24]byte
	copy(n[:], nonce)
	key := sha256.Sum256([]byte(auth))
	plain, ok := secretbox.Open(nil, data, &n, &key)
	if !ok {
		t.Fatal("secretbox open failed")
	}
	return strings.TrimRight(string(plain), " ")
}

func TestEncryptedAuthTokenRoundTrip(t *testing.T) {
	token, err := EncryptedAuthToken(fixtureAuth)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(token, "=") {
		t.Fatalf("UA token must be padding-free: %q", token)
	}
	if got := openToken(t, fixtureAuth, token); got != CoreProcAuthToken {
		t.Fatalf("decrypted token mismatch: %q", got)
	}
	if ua := UserAgent(token); !strings.HasPrefix(ua, "EnvKey-Client|Node|") {
		t.Fatalf("unexpected UA: %q", ua)
	}
}

// Ground truth from the TS crypto stack (tweetnacl + sjcl) over the same
// synthetic fixture auth: proves the Go client emits/accepts the same wire
// format as src-tauri/tests/fixtures/node-token.txt.
func TestTSNodeTokenDecryptsInGo(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../src-tauri/tests/fixtures/node-token.txt")
	if err != nil {
		t.Skipf("TS token fixture unavailable: %v", err)
	}
	if got := openToken(t, fixtureAuth, strings.TrimSpace(string(raw))); got != CoreProcAuthToken {
		t.Fatalf("TS token decrypted to %q", got)
	}
}
