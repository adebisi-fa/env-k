package auth

import (
	xcrypto "github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// GetAuthTokenKey mirrors models/auth_tokens.getAuthTokenKey: the auth token row
// lives under pkey = "<orgId>|tokens", skey = "<userId>|<deviceId>|<token>".
func GetAuthTokenKey(orgID, userID, deviceID, token string) db.DbKey {
	return db.DbKey{
		Pkey: orgID + "|tokens",
		Skey: userID + "|" + deviceID + "|" + token,
	}
}

// TokenMatches mirrors the getAuthToken guard sha256(token) == sha256(stored):
// a paranoid re-check that the looked-up row's token equals the presented one.
func TokenMatches(provided, stored string) bool {
	return xcrypto.Sha256(provided) == xcrypto.Sha256(stored)
}
