// Package coreproc talks to the transitional TS core process over its local
// HTTP API (docs/core-process-api.md): UA-token auth, GET /state, POST /action.
//
// The Go CLI does not reimplement core-process state logic in this task; the
// core process remains the source of truth until group 4 replaces it.
package coreproc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"golang.org/x/crypto/nacl/secretbox"
)

// CoreProcAuthToken is Client.CORE_PROC_AUTH_TOKEN
// (public/app/core/src/types/client/index.ts).
const CoreProcAuthToken = "envkey-core-process-auth-34e710d499b12d3a0bdb7bf5b3b038ea"

// AgentName is Client.CORE_PROC_AGENT_NAME.
const AgentName = "EnvKey-Client"

type tokenEnvelope struct {
	Nonce string `json:"nonce"`
	Data  string `json:"data"`
}

// EncryptedAuthToken derives the UA token from the device key's auth field:
// base64 of JSON {nonce,data} = secretbox(CORE_PROC_AUTH_TOKEN, sha256(auth)).
// The JSON plaintext is space-padded to a multiple of 3 so the base64 has no
// "=" (src-tauri/src/ua_auth.rs:229-236; server tolerates both forms).
func EncryptedAuthToken(auth string) (string, error) {
	if auth == "" {
		return "", fmt.Errorf("invalid device key")
	}
	key := sha256.Sum256([]byte(auth))
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	sealed := secretbox.Seal(nil, []byte(CoreProcAuthToken), &nonce, &key)
	plain, err := json.Marshal(tokenEnvelope{
		Nonce: base64.StdEncoding.EncodeToString(nonce[:]),
		Data:  base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		return "", err
	}
	for len(plain)%3 != 0 {
		plain = append(plain, ' ')
	}
	return base64.StdEncoding.EncodeToString(plain), nil
}

// UserAgent builds the authenticated UA string. The middle field is ignored by
// the server; Node is the TS CLI's tag.
func UserAgent(token string) string {
	return AgentName + "|Node|" + token
}
