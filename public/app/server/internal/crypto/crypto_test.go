package crypto

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type interopFixture struct {
	PublicKey string `json:"publicKey"`
	SecretKey string `json:"secretKey"`
	Sigs      []struct {
		Text     string `json:"text"`
		Detached string `json:"detached"`
		Sealed   string `json:"sealed"`
	} `json:"sigs"`
	Pubkeys []struct {
		Pubkey Pubkey `json:"pubkey"`
		Hash   string `json:"hash"`
	} `json:"pubkeys"`
	Base58 []struct {
		Hex     string `json:"hex"`
		Encoded string `json:"encoded"`
	} `json:"base58"`
}

func loadFixture(t *testing.T) interopFixture {
	t.Helper()
	b, err := os.ReadFile("testdata/interop.json")
	if err != nil {
		t.Fatalf("read fixture: %v (regenerate: node testdata/gen_fixtures.js)", err)
	}
	var f interopFixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return f
}

// tweetnacl signs → Go verifies (the direction the server actually runs).
func TestVerifyAgainstTweetNaCl(t *testing.T) {
	f := loadFixture(t)
	for _, s := range f.Sigs {
		if !VerifyDetached(s.Text, s.Detached, f.PublicKey) {
			t.Errorf("VerifyDetached(%q) = false, want true", s.Text)
		}
		msg, ok := Open(s.Sealed, f.PublicKey)
		if !ok || string(msg) != s.Text {
			t.Errorf("Open(%q) = %q,%v, want %q,true", s.Text, msg, ok, s.Text)
		}
		// tamper → must reject
		bad := s.Detached[:len(s.Detached)-2] + "ab"
		if VerifyDetached(s.Text, bad, f.PublicKey) {
			t.Errorf("tampered detached accepted for %q", s.Text)
		}
	}
}

// Go signs → byte-identical to tweetnacl (Ed25519 is deterministic, RFC 8032).
// Proves the reverse direction without the server needing to sign: the server
// verifies tweetnacl output; this shows Go's signer would produce the same bytes.
func TestGoSignsMatchesTweetNaCl(t *testing.T) {
	f := loadFixture(t)
	priv, err := base64.StdEncoding.DecodeString(f.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	// tweetnacl's 64-byte secretKey is seed(32)||publicKey(32); Go derives the
	// identical keypair (and deterministic signature) from the 32-byte seed.
	key := ed25519.NewKeyFromSeed(priv[:32])
	for _, s := range f.Sigs {
		sig := ed25519.Sign(key, []byte(s.Text)) // detached
		if got := base64.StdEncoding.EncodeToString(sig); got != s.Detached {
			t.Errorf("Go detached sig for %q = %s, want %s", s.Text, got, s.Detached)
		}
		sealed := append(append([]byte{}, sig...), []byte(s.Text)...) // sig||msg
		if got := base64.StdEncoding.EncodeToString(sealed); got != s.Sealed {
			t.Errorf("Go sealed for %q = %s, want %s", s.Text, got, s.Sealed)
		}
	}
}

func TestPubkeyHash(t *testing.T) {
	f := loadFixture(t)
	for _, p := range f.Pubkeys {
		if got := GetPubkeyHash(p.Pubkey); got != p.Hash {
			t.Errorf("GetPubkeyHash = %s, want %s", got, p.Hash)
		}
	}
}

func TestBase58(t *testing.T) {
	f := loadFixture(t)
	for _, v := range f.Base58 {
		b, err := hex.DecodeString(v.Hex)
		if err != nil {
			t.Fatal(err)
		}
		if got := Base58Encode(b); got != v.Encoded {
			t.Errorf("Base58Encode(%q) = %q, want %q", v.Hex, got, v.Encoded)
		}
	}
}

func TestSecureRandomAlphanumeric(t *testing.T) {
	const valid = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	for _, n := range []int{22, 10, 1} {
		s, err := SecureRandomAlphanumeric(n)
		if err != nil {
			t.Fatal(err)
		}
		if len(s) > n {
			t.Errorf("len(%q) = %d > %d", s, len(s), n)
		}
		for _, c := range s {
			if !strings.ContainsRune(valid, c) {
				t.Errorf("token %q has non-base58 char %q", s, c)
			}
		}
	}
	// two calls differ (randomness)
	a, _ := SecureRandomAlphanumeric(22)
	b, _ := SecureRandomAlphanumeric(22)
	if a == b {
		t.Errorf("two random tokens identical: %q", a)
	}
}

func TestGetPubkeyHashRawCanonicalOrder(t *testing.T) {
	tsOrder := json.RawMessage(`{"keys":{"signingKey":"sig","encryptionKey":"enc"},"signature":"s"}`)
	sortedOrder := json.RawMessage(`{"keys":{"encryptionKey":"enc","signingKey":"sig"},"signature":"s"}`)
	withoutSig := json.RawMessage(`{"keys":{"encryptionKey":"enc","signingKey":"sig"}}`)

	want := Sha256(`{"keys":{"signingKey":"sig","encryptionKey":"enc"},"signature":"s"}`)
	if got := GetPubkeyHashRaw(tsOrder); got != want {
		t.Fatalf("ts order hash = %s, want %s", got, want)
	}
	if got := GetPubkeyHashRaw(sortedOrder); got != want {
		t.Fatalf("go-sorted order hash = %s, want the TS hash %s", got, want)
	}
	wantNoSig := Sha256(`{"keys":{"signingKey":"sig","encryptionKey":"enc"}}`)
	if got := GetPubkeyHashRaw(withoutSig); got != wantNoSig {
		t.Fatalf("no-signature hash = %s, want %s", got, wantNoSig)
	}
	if got := GetPubkeyHashRaw(nil); got != "" {
		t.Fatalf("empty pubkey hash = %q", got)
	}
}
