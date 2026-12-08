package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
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

// validBearer verifies Authorization: Bearer <token>, the token-mode HTTP
// credential. The token is the same keyring-backed pairing token the UA mode
// derives (and `envk core token` prints); the device key stays on this side.
func (a *authenticator) validBearer(header string) bool {
	return a.validToken(bearerToken(header))
}

// validWS verifies the WebSocket handshake in token mode. Browsers cannot set
// headers on a WebSocket, so the handshake may carry the token as `?token=`;
// a non-browser client may use Authorization: Bearer instead.
func (a *authenticator) validWS(r *http.Request) bool {
	if token := bearerToken(r.Header.Get("Authorization")); token != "" {
		return a.validToken(token)
	}
	return a.validToken(r.URL.Query().Get("token"))
}

func (a *authenticator) validToken(token string) bool {
	if token == "" {
		return false
	}
	// Token mode only: verify against the pairing secret (rotated secret when
	// `core rotate-token` has written one, else the device key's auth field).
	// UA mode keeps verifying against dk.Auth directly.
	secret, err := state.PairingSecret(a.dir, a.keyring)
	if err != nil {
		return false
	}
	return VerifyToken(token, secret)
}

// bearerToken parses an Authorization header, accepting the scheme
// case-insensitively (RFC 7235).
func bearerToken(header string) string {
	const scheme = "bearer "
	if len(header) < len(scheme) || !strings.EqualFold(header[:len(scheme)], scheme) {
		return ""
	}
	return strings.TrimSpace(header[len(scheme):])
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
	parts := strings.Split(userAgent, "|")
	if len(parts) < 3 || parts[0] != coreproc.AgentName {
		return false
	}
	return VerifyToken(parts[2], auth)
}

// VerifyToken opens the token-mode bearer value: base64 of JSON {nonce,data}
// where {data,nonce} is secretbox(CORE_PROC_AUTH_TOKEN, sha256(deviceKey.auth))
// — the same envelope as the UA token. Both padded and unpadded base64 are
// accepted.
func VerifyToken(token, auth string) bool {
	if auth == "" || token == "" {
		return false
	}
	tokenRaw, err := decodeBase64Loose(token)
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
