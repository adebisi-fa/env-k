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
	"CREATE_SERVER":                         envs.CreateServer,
	"CREATE_LOCAL_KEY":                      envs.CreateLocalKey,
	"CREATE_RECOVERY_KEY":                   recovery.CreateRecoveryKey,
	"LOAD_RECOVERY_KEY":                     recovery.LoadRecoveryKey,
	"REDEEM_RECOVERY_KEY":                   recovery.RedeemRecoveryKey,
	"DELETE_LOCAL_KEY":                      envs.DeleteLocalKey,
	"GENERATE_KEY":                          envs.GenerateKey,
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
	"CREATE_EMAIL_VERIFICATION": {Handler: emailverify.Create},
	"CREATE_SESSION":            {Handler: sessions.CreateSession},
	"GET_SESSION":               {Authenticated: true, Handler: sessions.GetSession},
	"CLEAR_TOKEN":               {Authenticated: true, Handler: sessions.ClearToken},
	"CLEAR_USER_TOKENS":         {Authenticated: true, Handler: sessions.ClearUserTokens},
	"CLEAR_ORG_TOKENS":          {Authenticated: true, Handler: sessions.ClearOrgTokens},
	"AUTHENTICATE_CLI_KEY":      {Handler: cliusers.AuthenticateCliKey},
	"CHECK_ENVKEY":              {Handler: fetch.CheckEnvkey},
	"REGISTER":                  {Handler: register.Register},
	"BULK_GRAPH_ACTION":         {Authenticated: true, Handler: graphaction.Bulk(graphActions)},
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
		pool, err := db.Open()
		if err != nil {
			log.Fatalf("db: %v", err)
		}
		defer pool.Close()
		if err := migrate.Run(pool); err != nil {
			log.Fatalf("migrate: %v", err)
		}
		return
	}

	port := flag.Int("port", 3000, "port to listen on")
	socketPort := flag.Int("socket-port", int(getenvInt("SOCKET_PORT", 3002)),
		"port for the WebSocket listener (SOCKET_PORT)")
	uiDist := flag.String("ui-dist", getenv("ENVK_UI_DIST", ""),
		"directory with the web UI bundle to serve at /ui/ (ENVK_UI_DIST); empty disables it")
	flag.Parse()

	pool, err := db.Open()
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer pool.Close()

	env := &api.Env{
		NodeEnv:                getenv("NODE_ENV", "development"),
		CommunityAuthHash:      os.Getenv("COMMUNITY_AUTH_HASH"),
		DeploymentTag:          os.Getenv("DEPLOYMENT_TAG"),
		EmailTokenExpirationMs: getenvInt("EMAIL_TOKEN_EXPIRATION_MS", 86400000),
		FailoverSigningPubkey:  os.Getenv("FAILOVER_SIGNING_PUBKEY"),
	}
	mailer, err := email.FromEnv()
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
