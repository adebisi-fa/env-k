package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// fixtureDir is the committed TS-CLI-created state snapshot.
const fixtureDir = "../../testdata/state"

func TestLoadDeviceKeyFromTSSnapshot(t *testing.T) {
	dk, err := LoadDeviceKey(fixtureDir, nil)
	if err != nil {
		t.Fatalf("LoadDeviceKey: %v", err)
	}

	alnum22 := regexp.MustCompile(`^[A-Za-z0-9]{22}$`)
	if !alnum22.MatchString(dk.Auth) {
		t.Errorf("auth is not 22 alphanumerics: %q", dk.Auth)
	}
	if !alnum22.MatchString(dk.Key) {
		t.Errorf("key is not 22 alphanumerics: %q", dk.Key)
	}
}

func TestParseDeviceKeyVariants(t *testing.T) {
	dk, err := ParseDeviceKey(`{"auth":"abcdefghij0123456789","key":"klmnopqrst0123456789"}`)
	if err != nil || dk.Key == "" || dk.EncryptedKey != nil {
		t.Fatalf("plain key: %+v, %v", dk, err)
	}

	locked := `{"auth":"abcdefghij0123456789","encryptedKey":{"data":"ZA==","nonce":"bg==","salt":"c2E="}}`
	dk, err = ParseDeviceKey(locked)
	if err != nil || dk.Key != "" || dk.EncryptedKey == nil {
		t.Fatalf("locked key: %+v, %v", dk, err)
	}

	if _, err := ParseDeviceKey(`{"key":"k"}`); err == nil {
		t.Fatal("missing auth should fail")
	}
	if _, err := ParseDeviceKey(`not json`); err == nil {
		t.Fatal("invalid JSON should fail")
	}
}

func TestLockedDeviceKeyCannotReadState(t *testing.T) {
	_, err := loadWithDeviceKey(fixtureDir, &DeviceKey{Auth: "abcdefghij0123456789"})
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("want ErrLocked, got %v", err)
	}
}

func TestMissingStateFile(t *testing.T) {
	dir := t.TempDir()
	_, err := loadWithDeviceKey(dir, &DeviceKey{Auth: "abcdefghij0123456789", Key: "klmnopqrst0123456789"})
	if !errors.Is(err, ErrNoState) {
		t.Fatalf("want ErrNoState, got %v", err)
	}
}

func TestTSSnapshotLocalStateDecrypts(t *testing.T) {
	dk, err := LoadDeviceKey(fixtureDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := loadWithDeviceKey(fixtureDir, dk)
	if err != nil {
		t.Fatalf("loadWithDeviceKey: %v", err)
	}
	if len(st.OrgUserAccounts) != 1 {
		t.Fatalf("want 1 account, got %d", len(st.OrgUserAccounts))
	}
	for _, auth := range st.OrgUserAccounts {
		if auth.Email != "parity-admin@parity.local" && auth.Email != "parity-owner@parity.local" {
			t.Errorf("unexpected fixture email %q", auth.Email)
		}
		if auth.OrgName != "Parity Org" {
			t.Errorf("unexpected fixture org %q", auth.OrgName)
		}
	}
}

// TestUTF8LossyMatchesNode pins the conf PBKDF2 salt decoder to Node's
// Buffer#toString("utf8") replacement granularity (observed in Node 24).
func TestUTF8LossyMatchesNode(t *testing.T) {
	cases := []struct {
		in   []byte
		want string
	}{
		{[]byte{0xE0, 0xA0}, "\uFFFD"},
		{[]byte{0xED, 0xA0, 0x80}, "\uFFFD\uFFFD\uFFFD"},
		{[]byte{0xC0, 0x41, 0x80}, "\uFFFDA\uFFFD"},
		{[]byte{0xF0, 0x90}, "\uFFFD"},
		{[]byte{0xF4, 0x90, 0x80, 0x80}, "\uFFFD\uFFFD\uFFFD\uFFFD"},
		{[]byte{0x80, 0x80}, "\uFFFD\uFFFD"},
		{[]byte{0xE2, 0x28, 0xA1}, "\uFFFD(\uFFFD"},
		{[]byte("plain ascii"), "plain ascii"},
		{[]byte("héllo"), "héllo"},
	}
	for _, c := range cases {
		if got := string(utf8Lossy(c.in)); got != c.want {
			t.Errorf("utf8Lossy(% x) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestSyntheticStateFixtureFormat guards the file-store shape the tests build
// (also documents the TS ciphertext shape: {nonce,data}).
func TestSyntheticStateFixtureFormat(t *testing.T) {
	dir := t.TempDir()
	payload := `{"orgUserAccounts":{"u1":{"type":"clientUserAuth","deviceId":"d1","deviceName":"dev","userId":"u1","orgId":"o1","orgName":"Org","hostUrl":"h","email":"a@b.c","token":"t"}},"defaultAccountId":"u1"}`
	enc := mustEncrypt(t, payload, "abcdefghij012345678901")
	blob, err := json.Marshal(map[string]any{"local-state": enc})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileStoreFileName), blob, 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := loadWithDeviceKey(dir, &DeviceKey{Auth: "x", Key: "abcdefghij012345678901"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.Identity("")
	if err != nil {
		t.Fatal(err)
	}
	if id.UserID != "u1" || id.OrgName != "Org" || !id.SignedIn {
		t.Fatalf("unexpected identity: %+v", id)
	}
}

func mustEncrypt(t *testing.T, plaintext, key string) crypto.EncryptedData {
	t.Helper()
	return *crypto.EncryptSymmetric([]byte(plaintext), []byte(key))
}
