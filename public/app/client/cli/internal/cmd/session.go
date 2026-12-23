package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
)

var (
	errAuthRequired = errors.New("Authentication required. Use `envkey sign-in`, or `envkey accept-invite`")
	errLocked       = errors.New("EnvKey is locked. Please run `envkey unlock` then try again.")
	errNoAccounts   = errors.New("No EnvKey accounts are stored on this device.")
)

type session struct {
	client    *coreproc.Client
	state     *coreproc.State
	auth      *coreproc.Auth
	accountID string
	detected  *detectedProject
}

// defaultAppArg applies the detected app when the command omitted one.
func (s *session) defaultAppArg(arg string) string {
	if arg == "" && s.detected != nil {
		return s.detected.AppID
	}
	return arg
}

// defaultEnvArg applies the detected environment when omitted.
func (s *session) defaultEnvArg(arg string) string {
	if arg == "" && s.detected != nil {
		return s.detected.EnvironmentID
	}
	return arg
}

// initCore mirrors lib/core.ts initCore for the read commands: start the core
// process if needed (adopt a compatible one, otherwise spawn), fetch state,
// optionally authenticate and load the org graph. The TS CLI auto-starts the
// core from initCore; the Go CLI does the same in production. Tests/embeddings
// that inject CoreURL or ConfigDir own their core server, so they never spawn.
func (a *app) initCore(requireAuth bool) (*session, error) {
	return a.initCoreMode(requireAuth, false)
}

// initCoreForced mirrors initCore(argv, true, true): skip the default-account
// shortcuts so a multi-account device must choose explicitly (auto mode fails).
func (a *app) initCoreForced(requireAuth bool) (*session, error) {
	return a.initCoreMode(requireAuth, true)
}

func (a *app) initCoreMode(requireAuth, forceChooseAccount bool) (*session, error) {
	if a.opts.CoreURL == "" && a.opts.ConfigDir == "" {
		mode, err := a.resolveAuthMode("")
		if err != nil {
			return nil, err
		}
		if _, err := a.ensureCoreStarted(mode, nil); err != nil {
			return nil, err
		}
	}
	dir, err := state.Dir(a.opts.ConfigDir)
	if err != nil {
		return nil, err
	}
	kr := a.opts.Keyring
	if kr == nil {
		kr = state.DefaultKeyring()
	}
	client, err := coreproc.New(dir, kr)
	if err != nil {
		return nil, err
	}
	if a.opts.CoreURL != "" {
		client.BaseURL = a.opts.CoreURL
	}
	if !client.Alive() {
		return nil, errors.New("EnvKey core process is not running. Run `envkey core start` first.")
	}
	st, err := client.FetchState()
	if err != nil {
		return nil, err
	}
	if st.Locked {
		return nil, errLocked
	}
	// CLI-key auth (lib/auth.ts authenticate): the key takes precedence over
	// account selection and disables app detection.
	if key := a.cliKey(); key != "" {
		return a.initCLIKeySession(client, st, key)
	}
	if a.detected == nil {
		if cwd, err := os.Getwd(); err == nil {
			a.detected = detectProjectVerbose(st, cwd, a.verbosef)
		}
	}
	s := &session{client: client, state: st, detected: a.detected}
	if !requireAuth {
		return s, nil
	}

	account := a.account
	if account == "" && a.org == "" && a.detected != nil && a.detected.AccountID != "" {
		account = a.detected.AccountID
	}
	auth, err := selectAccountMode(st, account, a.org, forceChooseAccount)
	if err != nil {
		return nil, err
	}
	if auth.Type == "clientUserAuth" && (auth.Token == "" || !auth.HasPrivkey()) {
		return nil, errAuthRequired
	}
	client.AccountID = auth.UserID
	st, err = client.FetchState()
	if err != nil {
		return nil, err
	}
	if auth.HasPrivkey() && st.GraphUpdatedAt == nil {
		res, err := client.Dispatch(coreproc.Action{Type: "envkey/client/REFRESH_SESSION"})
		if err != nil {
			return nil, err
		}
		if !res.Success {
			return nil, fmt.Errorf("EnvKey CLI initialization error: %s", res.FailureReason())
		}
		st = res.State
	}
	s.state = st
	s.auth = auth
	s.accountID = auth.UserID
	s.detected = a.detected
	return s, nil
}

// cliKeyHash is sha256(key) hex, the cliKeyAccounts map key.
func cliKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// initCLIKeySession authenticates a CLI key through the core process and uses
// the key as the account context, mirroring lib/auth.ts + lib/core.ts initCore.
func (a *app) initCLIKeySession(client *coreproc.Client, st *coreproc.State, key string) (*session, error) {
	client.AccountID = key
	hash := cliKeyHash(key)
	auth, ok := st.CliKeyAccounts[hash]
	if !ok {
		res, err := client.Dispatch(coreproc.Action{
			Type:    "envkey/client/AUTHENTICATE_CLI_KEY",
			Payload: map[string]any{"cliKey": key},
		})
		if err != nil {
			return nil, err
		}
		if !res.Success {
			return nil, fmt.Errorf("EnvKey CLI initialization error: %s", res.FailureReason())
		}
		st = res.State
		auth, ok = st.CliKeyAccounts[hash]
		if !ok {
			return nil, errors.New("EnvKey CLI initialization error: CLI key authentication failed")
		}
	}
	s := &session{client: client, state: st, auth: &auth, accountID: key}
	// TS initCore re-dispatches AUTHENTICATE_CLI_KEY when the fetched state has
	// no graph (fresh device or stale cache).
	if st.GraphUpdatedAt == nil {
		res, err := client.Dispatch(coreproc.Action{
			Type:    "envkey/client/AUTHENTICATE_CLI_KEY",
			Payload: map[string]any{"cliKey": key},
		})
		if err != nil {
			return nil, err
		}
		if !res.Success {
			return nil, fmt.Errorf("EnvKey CLI initialization error: %s", res.FailureReason())
		}
		s.state = res.State
	}
	return s, nil
}

// selectAccount mirrors lib/auth.ts authenticate's non-interactive order:
// --account (disambiguated by --org), defaultAccountId, the only signed-in
// account, then the only stored account.
func selectAccount(st *coreproc.State, account, org string) (*coreproc.Auth, error) {
	return selectAccountMode(st, account, org, false)
}

// selectAccountForced mirrors authenticate(..., forceChooseAccount): the
// default account and single-signed-in shortcuts are skipped.
func selectAccountForced(st *coreproc.State, account, org string) (*coreproc.Auth, error) {
	return selectAccountMode(st, account, org, true)
}

func selectAccountMode(st *coreproc.State, account, org string, forceChooseAccount bool) (*coreproc.Auth, error) {
	accounts := make([]coreproc.Auth, 0, len(st.OrgUserAccounts))
	for _, a := range st.OrgUserAccounts {
		accounts = append(accounts, a)
	}
	if len(accounts) == 0 {
		return nil, errNoAccounts
	}

	var chosen *coreproc.Auth
	if account != "" {
		var candidates []coreproc.Auth
		for _, a := range accounts {
			if equalFold(a.Email, account) || a.UserID == account {
				candidates = append(candidates, a)
			}
		}
		switch {
		case len(candidates) == 1:
			chosen = &candidates[0]
		case len(candidates) > 1 && org != "":
			for i := range candidates {
				if equalFold(candidates[i].OrgName, org) {
					chosen = &candidates[i]
					break
				}
			}
			if chosen == nil {
				return nil, fmt.Errorf("no single account matching %q in org %q", account, org)
			}
		case len(candidates) > 1:
			return nil, errors.New("Multiple accounts found. Please specify an account with the --account flag.")
		default:
			return nil, fmt.Errorf("no account matching %q on this device", account)
		}
	} else if st.DefaultAccountID != "" && !forceChooseAccount {
		if a, ok := st.OrgUserAccounts[st.DefaultAccountID]; ok {
			chosen = &a
		}
	}
	if chosen == nil {
		var signedIn []coreproc.Auth
		for _, a := range accounts {
			if a.Token != "" {
				signedIn = append(signedIn, a)
			}
		}
		switch {
		case len(signedIn) == 1 && !forceChooseAccount:
			chosen = &signedIn[0]
		case len(accounts) == 1:
			chosen = &accounts[0]
		case len(accounts) > 1:
			return nil, errors.New("Multiple accounts found. Please specify an account with the --account flag.")
		}
	}
	if chosen == nil {
		return nil, errNoAccounts
	}
	if chosen.UserID == "" {
		return nil, errors.New("account entry has no userId")
	}
	return chosen, nil
}

// dispatch runs an action and keeps the session state in sync.
func (s *session) dispatch(action coreproc.Action) (*coreproc.DispatchResult, error) {
	res, err := s.client.Dispatch(action)
	if err != nil {
		return res, err
	}
	if res.State != nil {
		s.state = res.State
	}
	return res, nil
}

// actionFailure mirrors lib/args.ts logAndExitIfActionFailed semantics.
func actionFailure(res *coreproc.DispatchResult, message string) error {
	if res == nil {
		return errors.New(message)
	}
	if reason := res.FailureReason(); reason != "" {
		return fmt.Errorf("%s\n%s", message, reason)
	}
	// Kept for source parity: lib/args.ts has the same branch, but its err pick
	// already includes res.status, so a 401 reaches the line above as "401".
	if res.Status == 401 {
		return fmt.Errorf("%s\nAccess denied to the envkey core process", message)
	}
	return errors.New(message)
}

func equalFold(a, b string) bool {
	return strings.EqualFold(a, b)
}

// joinLines mirrors console.log(...args): arguments are joined by one space.
func joinLines(args []any) string {
	out := ""
	for i, arg := range args {
		if i > 0 {
			out += " "
		}
		out += fmt.Sprint(arg)
	}
	return out
}
