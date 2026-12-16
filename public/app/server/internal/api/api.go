// Package api holds what every action handler needs — the decoded action, the
// request transaction, the error type — so handlers never import the HTTP server.
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/email"
)

// Error is an Api.ApiError: a message plus the HTTP status to answer with.
type Error struct {
	Message string
	Status  int
	Name    string // error name, "Error" unless the TS sets one
}

func (e *Error) Error() string { return e.Message }

// Err builds the common Error with name "Error".
func Err(message string, status int) *Error {
	return &Error{Message: message, Status: status, Name: "Error"}
}

// Action is the request envelope: {type, payload, meta}. Payload stays raw so each
// handler decodes only what it reads.
type Action struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
	Meta    struct {
		Client struct {
			ClientName    string `json:"clientName"`
			ClientVersion string `json:"clientVersion"`
		} `json:"client"`
		Auth                auth.Params `json:"auth"`
		GraphUpdatedAt      int64       `json:"graphUpdatedAt"`
		LoggableType        string      `json:"loggableType"`
		LoggableType2       string      `json:"loggableType2"`
		FetchServiceVersion string      `json:"fetchServiceVersion"`
	} `json:"meta"`
}

// Env is the server configuration handlers branch on.
type Env struct {
	NodeEnv                string
	CommunityAuthHash      string
	DeploymentTag          string
	EmailTokenExpirationMs int64
	// FailoverSigningPubkey is FAILOVER_SIGNING_PUBKEY (base64 ed25519): signed
	// source IPs from the failover proxy are verified against it.
	FailoverSigningPubkey string
	// UIBaseURL is UI_BASE_URL: the canonical web UI base for emailed invite
	// links (e.g. https://envk.example.com/ui). Empty derives
	// https://<request host>/ui, the server's own mount.
	UIBaseURL string
	// Email sends transactional mail after commit; nil disables sending.
	Email *email.Sender
}

// Context is one action invocation. Tx is the request's transaction: a handler
// that returns without error has its transaction items committed with it.
type Context struct {
	Ctx    context.Context
	Tx     *sql.Tx
	Action *Action
	Now    int64
	Env    *Env
	Auth   *auth.Context
	// Host is the request Host without a default port; it is encoded into invite
	// and device-grant tokens (extractIpHost).
	Host string
	// RequestIP is the caller's IP (extractIpHost), used by firewall actions.
	RequestIP string
	// Prev is the org graph snapshot from before the action ran (the engine sets
	// it), for actions that diff encrypted-key state before/after.
	Prev map[string]*db.Object
	// Status lets a handler override the 200 success status (GET_SESSION's 304).
	Status int
	// TransactionID groups the log rows of one request; set by the server.
	TransactionID string
	// LogStatements are logs-table writes collected while the action ran; the
	// server executes them in the same transaction as the object writes.
	LogStatements []db.SqlStatement
	// SocketActionTypes are the graph sub-action types to broadcast to org
	// device sockets after a successful org action (handler.ts
	// resolveUserSocketUpdates).
	SocketActionTypes []string
	// SocketUserIDs narrows the org broadcast to these users (CLEAR_USER_TOKENS).
	SocketUserIDs []string
	// SocketClear closes matching live device sockets after commit; empty
	// UserID = every user in the org, empty DeviceID = every device of the user.
	SocketClear *SocketClear
	// UpdatedGeneratedEnvkeyIDs mirrors graphHandlerResult.updatedGeneratedEnvkeyIds:
	// envkey sockets receive an update after commit.
	UpdatedGeneratedEnvkeyIDs []string
	// ClearEnvkeySockets mirrors graphHandlerResult.clearEnvkeySockets:
	// matching envkey sockets close after commit.
	ClearEnvkeySockets []EnvkeySocketClear
	// PostCommit runs after the transaction commits (transactional emails —
	// TS postUpdateActions). Failures are logged, never surfaced.
	PostCommit []func()
}

// EnvkeySocketClear is one ClearEnvkeySocketParams entry: empty
// GeneratedEnvkeyID clears every envkey socket in the org.
type EnvkeySocketClear struct {
	OrgID             string
	GeneratedEnvkeyID string
}

// SocketClear is one clearUserSockets entry (handler.ts): a device, a user's
// devices, or an org's devices.
type SocketClear struct {
	OrgID    string
	UserID   string
	DeviceID string
}

// Handler runs an action and returns the response body plus the object-transaction
// items to commit atomically with it.
type Handler func(*Context) (any, db.ObjectTransactionItems, error)

// VersionGTE compares dotted numeric client versions (clients send release
// versions; the semver.gte cases in the TS handlers never see prereleases).
func VersionGTE(v, min string) bool {
	a, b := strings.Split(v, "."), strings.Split(min, ".")
	for i := 0; i < len(a) || i < len(b); i++ {
		an, bn := 0, 0
		if i < len(a) {
			an, _ = strconv.Atoi(a[i])
		}
		if i < len(b) {
			bn, _ = strconv.Atoi(b[i])
		}
		if an != bn {
			return an > bn
		}
	}
	return true
}

// UserID and OrgID are the authenticated caller's ids; empty when unauthenticated.
func (c *Context) UserID() string {
	if c.Auth == nil || c.Auth.User == nil {
		return ""
	}
	id, _ := c.Auth.User.Body["id"].(string)
	return id
}

func (c *Context) OrgID() string {
	if c.Auth == nil || c.Auth.Org == nil {
		return ""
	}
	id, _ := c.Auth.Org.Body["id"].(string)
	return id
}

// Route is a registered action: its handler plus whether the server must
// authenticate the request (meta.auth) before running it.
type Route struct {
	Handler       Handler
	Authenticated bool
}
