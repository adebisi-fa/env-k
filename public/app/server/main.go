// Command envk-server is the Go API server: the fork's production server
// (ported from the webpack apicommunity bundle, now the only runtime).
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/apps"
	"github.com/envkey/envkey/public/app/server/internal/blob"
	"github.com/envkey/envkey/public/app/server/internal/blocks"
	"github.com/envkey/envkey/public/app/server/internal/cliusers"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/devices"
	"github.com/envkey/envkey/public/app/server/internal/email"
	"github.com/envkey/envkey/public/app/server/internal/emailverify"
	"github.com/envkey/envkey/public/app/server/internal/envs"
	"github.com/envkey/envkey/public/app/server/internal/fetch"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
	"github.com/envkey/envkey/public/app/server/internal/invites"
	"github.com/envkey/envkey/public/app/server/internal/logactions"
	"github.com/envkey/envkey/public/app/server/internal/migrate"
	"github.com/envkey/envkey/public/app/server/internal/orgs"
	"github.com/envkey/envkey/public/app/server/internal/rbacactions"
	"github.com/envkey/envkey/public/app/server/internal/recovery"
	"github.com/envkey/envkey/public/app/server/internal/register"
	"github.com/envkey/envkey/public/app/server/internal/server"
	"github.com/envkey/envkey/public/app/server/internal/sessions"
	"github.com/envkey/envkey/public/app/server/internal/socket"
	"github.com/envkey/envkey/public/app/server/internal/trust"
	"github.com/envkey/envkey/public/app/server/internal/upgrades"
)

// version is the release stamp, injected at build time with
// -ldflags "-X main.version=<version>" (scripts/release/build_server.sh).
// Nothing else declares a server version: the tag is the input, the artifact's
// --version is the proof.
var version = "dev"

// graphActions are the ported graph actions, reachable both on their own and
// inside a BULK_GRAPH_ACTION.
var graphActions = map[string]graphaction.Handler{
	"CREATE_APP":                            apps.CreateApp,
	"DELETE_APP":                            apps.DeleteApp,
	"RENAME_APP":                            apps.RenameApp,
	"UPDATE_APP_SETTINGS":                   apps.UpdateAppSettings,
	"SET_APP_ALLOWED_IPS":                   apps.SetAppAllowedIPs,
	"GRANT_APP_ACCESS":                      apps.GrantAppAccess,
	"REMOVE_APP_ACCESS":                     apps.RemoveAppAccess,
	"CREATE_BLOCK":                          blocks.CreateBlock,
	"CONNECT_BLOCK":                         blocks.ConnectBlock,
	"DELETE_BLOCK":                          blocks.DeleteBlock,
	"DISCONNECT_BLOCK":                      blocks.DisconnectBlock,
	"REORDER_BLOCKS":                        blocks.ReorderBlocks,
	"RENAME_BLOCK":                          blocks.RenameBlock,
	"UPDATE_BLOCK_SETTINGS":                 blocks.UpdateBlockSettings,
	"CREATE_ENVIRONMENT":                    envs.CreateEnvironment,
	"DELETE_ENVIRONMENT":                    envs.DeleteEnvironment,
	"UPDATE_ENVIRONMENT_SETTINGS":           envs.UpdateEnvironmentSettings,
	"CREATE_VARIABLE_GROUP":                 envs.CreateVariableGroup,
	"DELETE_VARIABLE_GROUP":                 envs.DeleteVariableGroup,
	"CREATE_SERVER":                         envs.CreateServer,
	"DELETE_SERVER":                         envs.DeleteServer,
	"CREATE_LOCAL_KEY":                      envs.CreateLocalKey,
	"CREATE_RECOVERY_KEY":                   recovery.CreateRecoveryKey,
	"LOAD_RECOVERY_KEY":                     recovery.LoadRecoveryKey,
	"REDEEM_RECOVERY_KEY":                   recovery.RedeemRecoveryKey,
	"DELETE_LOCAL_KEY":                      envs.DeleteLocalKey,
	"GENERATE_KEY":                          envs.GenerateKey,
	"REVOKE_KEY":                            envs.RevokeKey,
	"REENCRYPT_ENVS":                        envs.ReencryptEnvs,
	"REVOKE_TRUSTED_PUBKEYS":                trust.RevokeTrustedPubkeys,
	"UPGRADE_SELF_HOSTED":                   upgrades.UpgradeSelfHosted,
	"UPGRADE_SELF_HOSTED_FORCE_CLEAR":       upgrades.UpgradeSelfHostedForceClear,
	"RENAME_ORG":                            orgs.RenameOrg,
	"DELETE_ORG":                            orgs.DeleteOrg,
	"REMOVE_FROM_ORG":                       orgs.RemoveUser,
	"UPDATE_USER_ROLE":                      orgs.UpdateUserRole,
	"CREATE_CLI_USER":                       cliusers.CreateCliUser,
	"RENAME_CLI_USER":                       cliusers.RenameCliUser,
	"DELETE_CLI_USER":                       cliusers.DeleteCliUser,
	"RENAME_USER":                           orgs.RenameUser,
	"STARTED_ORG_IMPORT":                    orgs.StartedOrgImport,
	"FINISHED_ORG_IMPORT":                   orgs.FinishedOrgImport,
	"UPDATE_ORG_SETTINGS":                   orgs.UpdateOrgSettings,
	"SET_ORG_ALLOWED_IPS":                   orgs.SetOrgAllowedIPs,
	"FETCH_ENVS":                            blob.FetchEnvs,
	"FETCH_LOGS":                            logactions.FetchLogs,
	"FETCH_DELETED_GRAPH":                   logactions.FetchDeletedGraph,
	"UPDATE_ENVS":                           envs.UpdateEnvs,
	"CREATE_DEVICE_GRANT":                   devices.CreateDeviceGrant,
	"LOAD_DEVICE_GRANT":                     devices.LoadDeviceGrant,
	"ACCEPT_DEVICE_GRANT":                   devices.AcceptDeviceGrant,
	"REVOKE_DEVICE":                         devices.RevokeDevice,
	"REVOKE_DEVICE_GRANT":                   devices.RevokeDeviceGrant,
	"FORGET_DEVICE":                         devices.ForgetDevice,
	"CREATE_INVITE":                         invites.CreateInvite,
	"REVOKE_INVITE":                         invites.RevokeInvite,
	"RBAC_CREATE_ENVIRONMENT_ROLE":          rbacactions.CreateEnvironmentRole,
	"RBAC_DELETE_ENVIRONMENT_ROLE":          rbacactions.DeleteEnvironmentRole,
	"RBAC_UPDATE_ENVIRONMENT_ROLE":          rbacactions.UpdateEnvironmentRole,
	"RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS": rbacactions.UpdateEnvironmentRoleSettings,
	"RBAC_REORDER_ENVIRONMENT_ROLES":        rbacactions.ReorderEnvironmentRoles,
	"LOAD_INVITE":                           invites.LoadInvite,
	"ACCEPT_INVITE":                         invites.AcceptInvite,
}

// routes maps action types (without the envkey/api/ prefix) to their handlers.
var routes = map[string]api.Route{
	"CREATE_EMAIL_VERIFICATION":               {Handler: emailverify.Create},
	"CHECK_EMAIL_TOKEN_VALID":                 {Handler: emailverify.Check},
	"CREATE_SESSION":                          {Handler: sessions.CreateSession},
	"GET_SESSION":                             {Authenticated: true, Handler: sessions.GetSession},
	"CLEAR_TOKEN":                             {Authenticated: true, Handler: sessions.ClearToken},
	"CLEAR_USER_TOKENS":                       {Authenticated: true, Handler: sessions.ClearUserTokens},
	"CLEAR_ORG_TOKENS":                        {Authenticated: true, Handler: sessions.ClearOrgTokens},
	"AUTHENTICATE_CLI_KEY":                    {Handler: cliusers.AuthenticateCliKey},
	"CHECK_ENVKEY":                            {Handler: fetch.CheckEnvkey},
	"FETCH_ENVKEY":                            {Handler: fetch.FetchEnvkey},
	"ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY": {Handler: fetch.UpdateTrustedRootPubkey},
	"UPDATE_TRUSTED_ROOT_PUBKEY":              {Authenticated: true, Handler: trust.UpdateTrustedRootPubkey},
	"REGISTER":                                {Handler: register.Register},
	"BULK_GRAPH_ACTION":                       {Authenticated: true, Handler: graphaction.Bulk(graphActions)},
}

func init() {
	for name := range graphActions {
		routes[name] = api.Route{Authenticated: true, Handler: graphaction.Single(graphActions)}
	}
}

func main() {
	// --version is the release gate's proof: the workflow builds with
	// -ldflags -X main.version=<tag> and refuses to publish unless the artifact
	// reports the tag it was cut from. Handled before flag parsing so it works
	// without a database, like `migrate`.
	if len(os.Args) > 1 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Println(version)
		return
	}

	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		fs := flag.NewFlagSet("envk-server migrate", flag.ExitOnError)
		dbf := registerDBFlags(fs)
		_ = fs.Parse(os.Args[2:])
		raw, err := dbf.raw(fs)
		if err != nil {
			log.Fatalf("db: %v", err)
		}
		pool, err := db.OpenRaw(raw)
		if err != nil {
			log.Fatalf("db: %v", err)
		}
		defer pool.Close()
		if err := migrate.Run(pool); err != nil {
			log.Fatalf("migrate: %v", err)
		}
		return
	}

	fs := flag.NewFlagSet("envk-server", flag.ExitOnError)
	port := fs.Int("port", 3000, "port to listen on")
	socketPort := fs.Int("socket-port", int(getenvInt("SOCKET_PORT", 3002)),
		"port for the WebSocket listener (SOCKET_PORT)")
	uiDist := fs.String("ui-dist", getenv("ENVK_UI_DIST", ""),
		"directory with the web UI bundle to serve at /ui/ (ENVK_UI_DIST); empty disables it")
	uiBaseURL := fs.String("ui-base-url", os.Getenv("UI_BASE_URL"),
		"canonical web UI base for emailed invite links (UI_BASE_URL); empty derives https://<host>/ui")
	nodeEnv := fs.String("node-env", getenv("NODE_ENV", "development"),
		"runtime environment (NODE_ENV)")
	communityAuthHash := fs.String("community-auth-hash", os.Getenv("COMMUNITY_AUTH_HASH"),
		"sha256 of the registration phrase (COMMUNITY_AUTH_HASH)")
	deploymentTag := fs.String("deployment-tag", os.Getenv("DEPLOYMENT_TAG"),
		"label echoed in logs and session payloads (DEPLOYMENT_TAG)")
	emailTokenExpirationMs := fs.Int64("email-token-expiration-ms",
		getenvInt("EMAIL_TOKEN_EXPIRATION_MS", 86400000),
		"verification-token lifetime in ms (EMAIL_TOKEN_EXPIRATION_MS)")
	failoverSigningPubkey := fs.String("failover-signing-pubkey", os.Getenv("FAILOVER_SIGNING_PUBKEY"),
		"base64 ed25519 key for failover-proxy-signed fetches (FAILOVER_SIGNING_PUBKEY)")
	senderEmail := fs.String("sender-email", os.Getenv("SENDER_EMAIL"),
		"From: address for transactional email (SENDER_EMAIL)")
	dbf := registerDBFlags(fs)
	smtpf := registerSMTPFlags(fs)
	_ = fs.Parse(os.Args[1:])

	raw, err := dbf.raw(fs)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	pool, err := db.OpenRaw(raw)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer pool.Close()

	env := &api.Env{
		NodeEnv:                *nodeEnv,
		CommunityAuthHash:      *communityAuthHash,
		DeploymentTag:          *deploymentTag,
		EmailTokenExpirationMs: *emailTokenExpirationMs,
		FailoverSigningPubkey:  *failoverSigningPubkey,
		UIBaseURL:              *uiBaseURL,
	}
	mailer, err := email.FromValues(smtpf.values(fs), *senderEmail, *nodeEnv)
	if err != nil {
		log.Fatalf("email: %v", err)
	}
	env.Email = mailer

	go func() {
		if err := socket.Start(pool, env, *socketPort); err != nil {
			log.Fatalf("socket server: %v", err)
		}
	}()

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("envk-server %s listening on %s", version, addr)
	if err := http.ListenAndServe(addr, server.Handler(pool, env, routes, *uiDist)); err != nil {
		log.Fatal(err)
	}
}

// dbFlags are the flattened -database-* flags. DATABASE_CREDENTIALS_JSON stays
// the env form; the CLI exposes its two fields directly.
type dbFlags struct {
	host, port, name, uri, user, password *string
}

func registerDBFlags(fs *flag.FlagSet) *dbFlags {
	return &dbFlags{
		host:     fs.String("database-host", getenv("DATABASE_HOST", ""), "MySQL host (DATABASE_HOST)"),
		port:     fs.String("database-port", getenv("DATABASE_PORT", ""), "MySQL port (DATABASE_PORT)"),
		name:     fs.String("database-name", getenv("DATABASE_NAME", ""), "MySQL database name (DATABASE_NAME)"),
		uri:      fs.String("database-uri", getenv("DATABASE_URI", ""), "mysql://user:pass@host:port/db (DATABASE_URI)"),
		user:     fs.String("database-user", "", "MySQL user (overrides DATABASE_CREDENTIALS_JSON)"),
		password: fs.String("database-password", "", "MySQL password (overrides DATABASE_CREDENTIALS_JSON)"),
	}
}

func (f *dbFlags) raw(fs *flag.FlagSet) (db.RawConfig, error) {
	set := flagsSet(fs)
	raw := db.RawConfigFromEnv()
	if set["database-host"] {
		raw.Host = *f.host
	}
	if set["database-port"] {
		raw.Port = *f.port
	}
	if set["database-name"] {
		raw.Name = *f.name
	}
	if set["database-uri"] {
		if set["database-host"] || set["database-port"] || set["database-name"] {
			return db.RawConfig{},
				fmt.Errorf("use -database-uri or -database-host/-database-port/-database-name, not both")
		}
		raw = db.RawConfig{URI: *f.uri, URISet: true}
	}
	if set["database-user"] {
		raw.User, raw.UserSet = *f.user, true
	}
	if set["database-password"] {
		raw.Password, raw.PasswordSet = *f.password, true
	}
	return raw, nil
}

// smtpFlags flatten SMTP_TRANSPORT_JSON for the CLI; the env form stays one
// JSON value.
type smtpFlags struct {
	host, user, pass *string
	port             *int
	secure           *bool
	rejectUnverified *bool
}

func registerSMTPFlags(fs *flag.FlagSet) *smtpFlags {
	return &smtpFlags{
		host:             fs.String("smtp-host", "", "SMTP host (overrides SMTP_TRANSPORT_JSON)"),
		port:             fs.Int("smtp-port", 587, "SMTP port (overrides SMTP_TRANSPORT_JSON)"),
		secure:           fs.Bool("smtp-secure", false, "use implicit TLS, typically port 465"),
		user:             fs.String("smtp-user", "", "SMTP user (overrides SMTP_TRANSPORT_JSON auth.user)"),
		pass:             fs.String("smtp-pass", "", "SMTP password (overrides SMTP_TRANSPORT_JSON auth.pass)"),
		rejectUnverified: fs.Bool("smtp-tls-reject-unauthorized", true, "verify the SMTP TLS certificate (false accepts self-signed relays)"),
	}
}

func (f *smtpFlags) values(fs *flag.FlagSet) email.Values {
	set := flagsSet(fs)
	return email.Values{
		TransportJSON:         os.Getenv("SMTP_TRANSPORT_JSON"),
		Host:                  *f.host,
		Port:                  *f.port,
		Secure:                *f.secure,
		User:                  *f.user,
		Password:              *f.pass,
		RejectUnauthorized:    *f.rejectUnverified,
		HostSet:               set["smtp-host"],
		PortSet:               set["smtp-port"],
		SecureSet:             set["smtp-secure"],
		UserSet:               set["smtp-user"],
		PasswordSet:           set["smtp-pass"],
		RejectUnauthorizedSet: set["smtp-tls-reject-unauthorized"],
	}
}

func flagsSet(fs *flag.FlagSet) map[string]bool {
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getenvInt(key string, fallback int64) int64 {
	if v, err := strconv.ParseInt(os.Getenv(key), 10, 64); err == nil {
		return v
	}
	return fallback
}
