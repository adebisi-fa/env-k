package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
	"golang.org/x/crypto/nacl/secretbox"
)

// authenticator loads the TS device key per request and verifies the UA
// token against it. The key is a small local file (or keyring entry), and
// task 4.2's state semantics need the same load anyway; no cache is kept so
// a device key created or unlocked after startup works immediately.
type authenticator struct {
	dir     string
	keyring state.Keyring
}

func (a *authenticator) valid(userAgent string) bool {
	dk, err := state.LoadDeviceKey(a.dir, a.keyring)
	if err != nil {
		return false
	}
	return VerifyUserAgent(userAgent, dk.Auth)
}

// VerifyUserAgent implements server.ts authenticateUserAgent: split the UA on
// "|", require the EnvKey-Client agent name (the middle platform tag is
// ignored), decode the base64 JSON {nonce,data} envelope, open the secretbox
// with sha256(deviceKey.auth), and compare the plaintext to
// Client.CORE_PROC_AUTH_TOKEN.
//
// Both `=`-padded and unpadded token base64 are accepted (docs quirk 10);
// the Go producer emits space-padded plaintext so its base64 has no "=".
func VerifyUserAgent(userAgent, auth string) bool {
	if auth == "" {
		return false
	}
	parts := strings.Split(userAgent, "|")
	if len(parts) < 3 || parts[0] != coreproc.AgentName {
		return false
	}
	tokenRaw, err := decodeBase64Loose(parts[2])
	if err != nil {
		return false
	}
	var envelope struct {
		Nonce string `json:"nonce"`
		Data  string `json:"data"`
	}
	if err := json.Unmarshal(tokenRaw, &envelope); err != nil {
		return false
	}
	nonceBytes, err := decodeBase64Loose(envelope.Nonce)
	if err != nil || len(nonceBytes) != 24 {
		return false
	}
	sealed, err := decodeBase64Loose(envelope.Data)
	if err != nil || len(sealed) < secretbox.Overhead {
		return false
	}
	var nonce [24]byte
	copy(nonce[:], nonceBytes)
	key := sha256.Sum256([]byte(auth))
	plain, ok := secretbox.Open(nil, sealed, &nonce, &key)
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare(plain, []byte(coreproc.CoreProcAuthToken)) == 1
}

func decodeBase64Loose(value string) ([]byte, error) {
	if out, err := base64.StdEncoding.DecodeString(value); err == nil {
		return out, nil
	}
	return base64.RawStdEncoding.DecodeString(value)
}
