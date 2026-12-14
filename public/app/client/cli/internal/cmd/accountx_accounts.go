package cmd

// Ports of cli-ts/src/commands/accounts_cmd/*.ts (accept-invite, sign-in,
// sign-out, lock, unlock, set-passphrase, set-lockout, set-default,
// set-default-device-name, forget) plus the auth helpers from lib/auth.ts and
// lib/crypto.ts they share.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/app/client/cli/internal/prompt"
	"github.com/envkey/envkey/public/app/client/cli/internal/state"
)

var errSelfHostedSignInUnsupported = errors.New(
	"Signing in to a pending self-hosted deployment is not supported in this build.")

// appxIfAutoFail writes the auto-mode error object (alwaysWriteError) and
// returns whether auto mode consumed it.
func (a *app) appxIfAutoFail(message string) bool {
	if a.mode != nil && a.mode.IsAuto() {
		a.mode.Fail(message)
		return true
	}
	return false
}

// appxCoreSessionIgnoringLock opens a session for the lock/unlock commands,
// which run while the device is locked (lib/core.ts passes ignoreLocked).
func (a *app) appxCoreSessionIgnoringLock() (*session, error) {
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
	return &session{client: client, state: st}, nil
}

// appxGeneratedRecoveryKey reads the generated key from refreshed state.
func appxGeneratedRecoveryKey(st *coreproc.State) string {
	var generated struct {
		EncryptionKey string `json:"encryptionKey"`
	}
	if len(st.GeneratedRecoveryKey) > 0 {
		_ = json.Unmarshal(st.GeneratedRecoveryKey, &generated)
	}
	return generated.EncryptionKey
}

// --- account selection ----------------------------------------------------

// appxSortedAccounts returns org accounts in deterministic order (TS
// Object.values preserves insertion order; the CLI only needs a stable list).
func appxSortedAccounts(st *coreproc.State) []coreproc.Auth {
	accounts := make([]coreproc.Auth, 0, len(st.OrgUserAccounts))
	for _, acct := range st.OrgUserAccounts {
		accounts = append(accounts, acct)
	}
	sort.SliceStable(accounts, func(i, j int) bool {
		if accounts[i].OrgName != accounts[j].OrgName {
			return accounts[i].OrgName < accounts[j].OrgName
		}
		return accounts[i].Email < accounts[j].Email
	})
	return accounts
}

// appxAuthFromEmail mirrors lib/auth.ts authFromEmail.
func appxAuthFromEmail(st *coreproc.State, emailOrUserID, org string, accounts []coreproc.Auth) *coreproc.Auth {
	var candidates []coreproc.Auth
	for _, acct := range accounts {
		if acct.Email == emailOrUserID || acct.UserID == emailOrUserID {
			candidates = append(candidates, acct)
		}
	}
	if len(candidates) == 1 {
		copy := candidates[0]
		return &copy
	}
	if len(candidates) > 1 {
		if org != "" {
			for i := range candidates {
				if strings.EqualFold(candidates[i].OrgName, org) {
					copy := candidates[i]
					return &copy
				}
			}
			return nil
		}
		return nil
	}
	return nil
}

// appxChooseAccount mirrors lib/auth.ts chooseAccount.
func (a *app) appxChooseAccount(st *coreproc.State, signedInOnly, includePending bool, accounts []coreproc.Auth) (*coreproc.Auth, error) {
	options := make([]prompt.Option, 0, len(accounts))
	for _, acct := range accounts {
		if signedInOnly && acct.Token == "" {
			continue
		}
		options = append(options, prompt.Option{
			Value: acct.UserID,
			Label: acct.OrgName + " - " + acct.Email,
		})
	}
	if includePending {
		for i, raw := range st.PendingSelfHosted {
			var pending coreproc.Auth
			if json.Unmarshal(raw, &pending) != nil {
				continue
			}
			options = append(options, prompt.Option{
				Value: strconv.Itoa(i),
				Label: pending.OrgName + " - " + pending.Email,
			})
		}
	}
	if len(options) == 0 {
		return nil, nil
	}
	id, err := a.appxSelect("Select an account on this device:", options)
	if err != nil {
		return nil, err
	}
	if n, err := strconv.Atoi(id); err == nil && n >= 0 && n < len(st.PendingSelfHosted) {
		if _, ok := st.OrgUserAccounts[id]; !ok && includePending {
			var pending coreproc.Auth
			if json.Unmarshal(st.PendingSelfHosted[n], &pending) == nil {
				pending.Type = "pendingSelfHostedDeployment"
				return &pending, nil
			}
		}
	}
	if acct, ok := st.OrgUserAccounts[id]; ok {
		return &acct, nil
	}
	return nil, nil
}

// --- passphrases ----------------------------------------------------------

// appxPromptNewPassphrase mirrors lib/crypto.ts promptPassphrase with
// isNewPassphrase: min 10 characters and a confirmation. The value is never
// printed or logged.
func (a *app) appxPromptNewPassphrase(label string) (string, error) {
	p, err := a.prompter()
	if err != nil {
		return "", err
	}
	for {
		passphrase, err := p.Password(label)
		if err != nil {
			return "", err
		}
		if len(passphrase) < 10 {
			fmt.Fprintln(a.err, "Must be at least 10 characters.")
			continue
		}
		confirm, err := p.Password("Confirm passphrase:")
		if err != nil {
			return "", err
		}
		if confirm == passphrase {
			return passphrase, nil
		}
		fmt.Fprintln(a.err, "Confirmation doesn't match.")
	}
}

// appxEnsurePassphrase mirrors lib/crypto.ts promptPassphrase when the device
// has no passphrase yet (lock and set-lockout call it).
func (a *app) appxEnsurePassphrase(s *session) error {
	if s.state.RequiresPassphrase {
		return nil
	}
	passphrase, err := a.appxPromptNewPassphrase("Set a passphrase. Min 10 characters:")
	if err != nil {
		return err
	}
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/SET_DEVICE_PASSPHRASE",
		Payload: map[string]any{"passphrase": passphrase},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return fmt.Errorf("Error setting passphrase.")
	}
	return nil
}

// --- accept-invite --------------------------------------------------------

type appxRequiresExternalAuth struct {
	ID                     string `json:"id"`
	Provider               string `json:"provider"`
	ExternalAuthProviderID string `json:"externalAuthProviderId"`
	OrgID                  string `json:"orgId"`
	Type                   string `json:"type"`
}

// runAccountsAcceptInvite mirrors accounts_cmd/accept_invite.ts.
func (a *app) runAccountsAcceptInvite(inviteToken, encryptionToken, name string) error {
	s, err := a.initCore(false)
	if err != nil {
		return err
	}

	if inviteToken == "" || encryptionToken == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		if inviteToken == "" {
			inviteToken, err = p.Password("Invite token:")
			if err != nil {
				return err
			}
		}
		if encryptionToken == "" {
			encryptionToken, err = p.Password("Encryption token:")
			if err != nil {
				return err
			}
		}
	}

	parts := strings.Split(inviteToken, "_")
	if len(parts) < 3 {
		return fmt.Errorf("Invite token is invalid.")
	}
	var loadAction, acceptAction string
	switch parts[0] {
	case "i":
		loadAction, acceptAction = "envkey/client/LOAD_INVITE", "envkey/client/ACCEPT_INVITE"
	case "dg":
		loadAction, acceptAction = "envkey/client/LOAD_DEVICE_GRANT", "envkey/client/ACCEPT_DEVICE_GRANT"
	default:
		return fmt.Errorf("Invite Token is invalid")
	}

	res, err := s.dispatch(coreproc.Action{
		Type: loadAction,
		Payload: map[string]any{
			"emailToken":      inviteToken,
			"encryptionToken": encryptionToken,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		var result struct {
			Payload appxRequiresExternalAuth `json:"payload"`
		}
		if len(res.ResultAction) > 0 {
			_ = json.Unmarshal(res.ResultAction, &result)
		}
		if result.Payload.Type != "requiresExternalAuthError" {
			return actionFailure(res, "Invite could not be loaded.")
		}
		if err := a.appxAcceptInviteExternalAuth(s, result.Payload, loadAction, inviteToken, encryptionToken); err != nil {
			return err
		}
	}

	a.line("Invite loaded and verified.")

	accountID := ""
	sentByID := ""
	if len(s.state.CompletedExternalAuth) > 0 {
		var completed struct {
			UserID   string `json:"userId"`
			SentByID string `json:"sentById"`
			AuthType string `json:"authType"`
		}
		if json.Unmarshal(s.state.CompletedExternalAuth, &completed) == nil {
			accountID, sentByID = completed.UserID, completed.SentByID
		}
	}
	if len(s.state.LoadedInvite) > 0 {
		var invite struct {
			InviteeID       string `json:"inviteeId"`
			InvitedByUserID string `json:"invitedByUserId"`
		}
		if json.Unmarshal(s.state.LoadedInvite, &invite) == nil {
			if accountID == "" {
				accountID = invite.InviteeID
			}
			if sentByID == "" {
				sentByID = invite.InvitedByUserID
			}
		}
	}
	if len(s.state.LoadedDeviceGrant) > 0 {
		var grant struct {
			GranteeID       string `json:"granteeId"`
			GrantedByUserID string `json:"grantedByUserId"`
		}
		if json.Unmarshal(s.state.LoadedDeviceGrant, &grant) == nil {
			if accountID == "" {
				accountID = grant.GranteeID
			}
			if sentByID == "" {
				sentByID = grant.GrantedByUserID
			}
		}
	}
	if accountID == "" {
		return fmt.Errorf("Invite could not be loaded.")
	}

	if err := a.appxRefreshAccount(s, accountID); err != nil {
		return err
	}

	invitedOrGrantedBy := s.state.Graph[sentByID]
	if invitedOrGrantedBy.Type == "" {
		return fmt.Errorf("Failed to load the inviting user: %s", sentByID)
	}
	senderID := invitedOrGrantedBy.ID
	if invitedOrGrantedBy.Type != coreproc.TypeOrgUser {
		senderID = invitedOrGrantedBy.UserID
	}
	sender := s.state.Graph[senderID]
	a.line("Sent by:", sender.FirstName+" "+sender.LastName+" <"+sender.Email+">")
	a.line("Please ensure you know and trust this sender before proceeding.")

	if name == "" {
		existing := map[string]bool{}
		for _, device := range s.state.Graph.OrgUserDevices() {
			if device.UserID == accountID {
				existing[strings.ToLower(strings.TrimSpace(device.Name))] = true
			}
		}
		p, err := a.prompter()
		if err != nil {
			return err
		}
		for {
			name, err = p.Text("Name of this device:", s.state.DefaultDeviceName)
			if err != nil {
				return err
			}
			if !existing[strings.ToLower(strings.TrimSpace(name))] {
				break
			}
			fmt.Fprintln(a.err, "You already have a device with this name")
		}
	}

	s.client.AccountID = accountID
	acceptRes, err := s.dispatch(coreproc.Action{
		Type: acceptAction,
		Payload: map[string]any{
			"deviceName":      name,
			"emailToken":      inviteToken,
			"encryptionToken": encryptionToken,
		},
	})
	if err != nil {
		return err
	}
	if !acceptRes.Success {
		return actionFailure(acceptRes, "Failed to accept the invite.")
	}

	recoveryKey := ""
	if s.state.Graph.HasOrgPermission(accountID, "org_generate_recovery_key") {
		genRes, err := s.dispatch(coreproc.Action{Type: "envkey/client/CREATE_RECOVERY_KEY"})
		if err != nil {
			return err
		}
		if genRes.Success {
			recoveryKey = appxGeneratedRecoveryKey(s.state)
		}
	}

	if !a.auto() {
		if err := a.appxEnforceDeviceSecurity(s); err != nil {
			return err
		}
	}

	acct, ok := s.state.OrgUserAccounts[accountID]
	if !ok {
		acct = coreproc.Auth{Type: "clientUserAuth", UserID: accountID}
	}
	isDefault := s.state.DefaultAccountID == accountID
	a.printAccount(s.state, accountID, acct, isDefault)

	if recoveryKey != "" {
		a.line("\nRecovery Key:\n")
		a.line(recoveryKey)
		a.line("")
	}

	fields := cliout.Object{
		{Key: "id", Value: accountID},
		{Key: "isDefault", Value: isDefault},
	}
	if recoveryKey != "" {
		fields = append(fields, cliout.Field{Key: "recoveryKey", Value: recoveryKey})
	}
	return a.writeOut(fields)
}

// appxAcceptInviteExternalAuth runs the SAML invite/device-grant flow and
// waits for the background session.
func (a *app) appxAcceptInviteExternalAuth(s *session, requires appxRequiresExternalAuth, loadAction, inviteToken, encryptionToken string) error {
	if requires.Provider == "" || requires.ExternalAuthProviderID == "" || requires.OrgID == "" {
		return fmt.Errorf("Not enough information to authenticate using external provider. There may be a configuration problem.\n%s",
			fmt.Sprintf(`{"provider":%q,"externalAuthProviderId":%q,"orgId":%q}`,
				requires.Provider, requires.ExternalAuthProviderID, requires.OrgID))
	}
	switch requires.Provider {
	case "saml":
	case "github_hosted", "gitlab_hosted":
		return fmt.Errorf("Hosted OAuth is not supported")
	case "github", "gitlab", "google":
		return fmt.Errorf("OAuth cloud is not supported")
	default:
		return fmt.Errorf("Error setting up external auth provider %s not supported", requires.Provider)
	}

	a.line("Generating external auth request. You will be prompted to log in with SAML.")
	authType := "accept_invite"
	if loadAction == "envkey/client/LOAD_DEVICE_GRANT" {
		authType = "accept_device_grant"
	}
	res, err := s.dispatch(coreproc.Action{
		Type: "envkey/client/CREATE_EXTERNAL_AUTH_SESSION_FOR_INVITE",
		Payload: map[string]any{
			"authMethod":             "saml",
			"provider":               "saml",
			"authType":               authType,
			"authObjectId":           requires.ID,
			"externalAuthProviderId": requires.ExternalAuthProviderID,
			"orgId":                  requires.OrgID,
			"loadActionType":         loadAction,
			"emailToken":             inviteToken,
			"encryptionToken":        encryptionToken,
		},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed creating SAML pending session.")
	}

	for i := 0; i < 300; i++ {
		if len(s.state.CompletedExternalAuth) > 0 {
			return nil
		}
		fmt.Fprint(a.err, ".")
		time.Sleep(950 * time.Millisecond)
		st, err := s.client.FetchState()
		if err != nil {
			return err
		}
		s.state = st
	}
	return fmt.Errorf("External login timed out")
}

// appxRefreshAccount fetches state for one account.
func (a *app) appxRefreshAccount(s *session, accountID string) error {
	s.client.AccountID = accountID
	st, err := s.client.FetchState()
	if err != nil {
		return err
	}
	s.state = st
	return nil
}

// appxEnforceDeviceSecurity mirrors the required passphrase/lockout part of
// lib/crypto.ts enforceDeviceSecuritySettings.
func (a *app) appxEnforceDeviceSecurity(s *session) error {
	org := s.state.Graph.Org()
	if org == nil {
		return nil
	}
	var settings coreproc.OrgSettings
	if len(org.Settings) > 0 {
		_ = json.Unmarshal(org.Settings, &settings)
	}
	if settings.Crypto.RequiresPassphrase && !s.state.RequiresPassphrase {
		passphrase, err := a.appxPromptNewPassphrase(
			"Set a device passphrase (required by org--min 10 characters):")
		if err != nil {
			return err
		}
		res, err := s.dispatch(coreproc.Action{
			Type:    "envkey/client/SET_DEVICE_PASSPHRASE",
			Payload: map[string]any{"passphrase": passphrase},
		})
		if err != nil {
			return err
		}
		if !res.Success {
			return fmt.Errorf("Error setting passphrase.")
		}
	}
	if settings.Crypto.RequiresLockout && (s.state.LockoutMs == nil || *s.state.LockoutMs == 0) {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		answer, err := p.Text("Minutes of inactivity before lockout:", "120")
		if err != nil {
			return err
		}
		minutes, err := strconv.Atoi(strings.TrimSpace(answer))
		if err != nil || minutes < 1 {
			minutes = 120
		}
		res, err := s.dispatch(coreproc.Action{
			Type:    "envkey/client/SET_DEVICE_LOCKOUT",
			Payload: map[string]any{"lockoutMs": int64(minutes) * 60 * 1000},
		})
		if err != nil {
			return err
		}
		if !res.Success {
			return fmt.Errorf("There was a problem setting the lockout.")
		}
	}
	return nil
}

// --- sign-in / sign-out ---------------------------------------------------

// runAccountsSignIn mirrors accounts_cmd/sign_in.ts.
func (a *app) runAccountsSignIn(orgID string) error {
	s, err := a.initCore(false)
	if err != nil {
		return err
	}
	accounts := appxSortedAccounts(s.state)
	if len(accounts) == 0 {
		if len(s.state.PendingSelfHosted) > 0 {
			return errSelfHostedSignInUnsupported
		}
		a.printNoAccountsHelp()
		return a.succeed()
	}

	var auth *coreproc.Auth
	switch {
	case a.account != "":
		auth = appxAuthFromEmail(s.state, a.account, "", accounts)
		if auth == nil {
			for _, raw := range s.state.PendingSelfHosted {
				var pending coreproc.Auth
				if json.Unmarshal(raw, &pending) == nil && pending.Email == a.account {
					return errSelfHostedSignInUnsupported
				}
			}
		}
	case orgID != "":
		for i := range accounts {
			if accounts[i].OrgID == orgID {
				copy := accounts[i]
				auth = &copy
				break
			}
		}
		if auth == nil {
			return fmt.Errorf("No account for this organization exists on your device.\n\nGet an invitation or device authorization, accept it with envkey accept-invite and try again.")
		}
	}

	if auth == nil {
		switch {
		case len(accounts) == 1 && len(s.state.PendingSelfHosted) == 0 && a.account == "":
			copy := accounts[0]
			auth = &copy
		case len(accounts) == 0:
			return fmt.Errorf("There are no accounts on this device.")
		default:
			auth, err = a.appxChooseAccount(s.state, false, true, accounts)
			if err != nil {
				return err
			}
		}
	}
	if auth == nil {
		if a.appxIfAutoFail("No accounts are available") {
			return nil
		}
		fmt.Fprintln(a.err, "No accounts are available")
		return nil
	}
	if auth.Type == "pendingSelfHostedDeployment" {
		return errSelfHostedSignInUnsupported
	}

	signedInAuth, err := a.appxSignIn(s, auth)
	if err != nil {
		return err
	}

	a.line("Signed in to EnvKey.\n")
	acct := coreproc.Auth{}
	if signedInAuth != nil {
		acct = *signedInAuth
	}
	a.printAccount(s.state, acct.UserID, acct, s.state.DefaultAccountID == acct.UserID)
	a.line("")
	return a.succeed()
}

// appxSignIn mirrors lib/auth.ts signIn for email and SAML providers.
func (a *app) appxSignIn(s *session, auth *coreproc.Auth) (*coreproc.Auth, error) {
	s.client.AccountID = auth.UserID
	var emailVerificationToken, externalAuthSessionID string

	switch auth.Provider {
	case "email":
		res, err := s.dispatch(coreproc.Action{
			Type: "envkey/api/CREATE_EMAIL_VERIFICATION",
			Payload: map[string]any{
				"email":    auth.Email,
				"authType": "sign_in",
			},
		})
		if err != nil {
			return nil, err
		}
		if !res.Success {
			// TS signIn retries once when the producer switched the account's
			// provider (signInWrongProviderError / requiresEmailAuthError).
			if updated, ok := s.state.OrgUserAccounts[auth.UserID]; ok && updated.Provider != "" && updated.Provider != auth.Provider {
				*auth = updated
				return a.appxSignIn(s, auth)
			}
			return nil, actionFailure(res, "Failed creating an email verification token.")
		}
		p, err := a.prompter()
		if err != nil {
			return nil, err
		}
		emailVerificationToken, err = p.Password(
			"Sign In → an email verification was just sent to " + auth.Email + ". Paste it here:")
		if err != nil {
			return nil, err
		}
		for {
			checkRes, err := s.dispatch(coreproc.Action{
				Type: "envkey/api/CHECK_EMAIL_TOKEN_VALID",
				Payload: map[string]any{
					"email": auth.Email,
					"token": emailVerificationToken,
				},
			})
			if err != nil {
				return nil, err
			}
			if checkRes.Success {
				break
			}
			emailVerificationToken, err = p.Password("Sign in token invalid. Please try again:")
			if err != nil {
				return nil, err
			}
		}
		a.line("Email verified.\n")
	case "saml":
		providerID := s.state.OrgUserAccounts[auth.UserID].ExternalAuthProviderID
		res, err := s.dispatch(coreproc.Action{
			Type: "envkey/client/CREATE_EXTERNAL_AUTH_SESSION_FOR_LOGIN",
			Payload: map[string]any{
				"waitOpenMs":             1500,
				"authMethod":             "saml",
				"provider":               "saml",
				"externalAuthProviderId": providerID,
				"orgId":                  auth.OrgID,
				"userId":                 auth.UserID,
			},
		})
		if err != nil {
			return nil, err
		}
		if !res.Success {
			return nil, actionFailure(res, "Failed creating SAML pending session")
		}
		a.line("You will be prompted to authenticate externally")
		completed := false
		for i := 0; i < 300; i++ {
			st, err := s.client.FetchState()
			if err != nil {
				return nil, err
			}
			s.state = st
			if len(s.state.CompletedExternalAuth) > 0 {
				completed = true
				break
			}
			fmt.Fprint(a.err, ".")
			time.Sleep(950 * time.Millisecond)
		}
		if !completed {
			return nil, fmt.Errorf("External login timed out")
		}
		var completedAuth struct {
			ExternalAuthSessionID string `json:"externalAuthSessionId"`
		}
		_ = json.Unmarshal(s.state.CompletedExternalAuth, &completedAuth)
		externalAuthSessionID = completedAuth.ExternalAuthSessionID
		a.line("Successfully logged in with SAML.")
	default:
		return nil, fmt.Errorf("External provider %s is not yet supported", auth.Provider)
	}

	payload := map[string]any{"accountId": auth.UserID}
	if emailVerificationToken != "" {
		payload["emailVerificationToken"] = emailVerificationToken
	}
	if externalAuthSessionID != "" {
		payload["externalAuthSessionId"] = externalAuthSessionID
	}
	res, err := s.dispatch(coreproc.Action{Type: "envkey/client/CREATE_SESSION", Payload: payload})
	if err != nil {
		return nil, err
	}
	if !res.Success {
		return nil, actionFailure(res, "Signing in failed.")
	}
	if acct, ok := s.state.OrgUserAccounts[auth.UserID]; ok {
		return &acct, nil
	}
	return auth, nil
}

// runAccountsSignOut mirrors accounts_cmd/sign_out.ts.
func (a *app) runAccountsSignOut() error {
	s, err := a.initCore(false)
	if err != nil {
		return err
	}
	var signedIn []coreproc.Auth
	for _, acct := range appxSortedAccounts(s.state) {
		if acct.Token != "" {
			signedIn = append(signedIn, acct)
		}
	}
	if len(signedIn) == 0 {
		a.line("You are not signed in.")
		return a.succeed()
	}

	var authToSignOut *coreproc.Auth
	if a.account != "" {
		authToSignOut = appxAuthFromEmail(s.state, a.account, a.org, signedIn)
	} else if s.state.DefaultAccountID != "" {
		if acct, ok := s.state.OrgUserAccounts[s.state.DefaultAccountID]; ok {
			authToSignOut = &acct
		}
	} else if len(signedIn) == 1 {
		copy := signedIn[0]
		authToSignOut = &copy
	} else {
		authToSignOut, err = a.appxChooseAccount(s.state, true, false, signedIn)
		if err != nil {
			return err
		}
	}
	if authToSignOut == nil {
		a.line("You are not signed in.")
		return a.succeed()
	}

	s.client.AccountID = authToSignOut.UserID
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/SIGN_OUT",
		Payload: map[string]any{"accountId": authToSignOut.UserID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		a.line("")
		return fmt.Errorf("Sign out failed.%s", res.FailureReason())
	}
	a.line("Signed out of account: " + authToSignOut.OrgName + " - " + authToSignOut.Email + ".")
	return a.succeed()
}

// --- device lock ----------------------------------------------------------

// runAccountsLock mirrors accounts_cmd/lock.ts.
func (a *app) runAccountsLock() error {
	s, err := a.appxCoreSessionIgnoringLock()
	if err != nil {
		return err
	}
	if err := a.appxEnsurePassphrase(s); err != nil {
		return err
	}
	res, err := s.dispatch(coreproc.Action{Type: "envkey/client/LOCK_DEVICE"})
	if err != nil {
		return err
	}
	if !res.Success {
		return fmt.Errorf("There was a problem locking EnvKey.")
	}
	a.line("EnvKey is locked on this device.")
	return a.succeed()
}

// runAccountsUnlock mirrors accounts_cmd/unlock.ts.
func (a *app) runAccountsUnlock() error {
	s, err := a.appxCoreSessionIgnoringLock()
	if err != nil {
		return err
	}
	if !s.state.Locked {
		a.line("EnvKey is already unlocked.")
		return a.succeed()
	}
	p, err := a.prompter()
	if err != nil {
		return err
	}
	passphrase, err := p.Password("EnvKey is locked. Enter this device's passphrase to unlock:")
	if err != nil {
		return err
	}
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/UNLOCK_DEVICE",
		Payload: map[string]any{"passphrase": passphrase},
	})
	if err != nil {
		return err
	}
	if res.Status == http.StatusForbidden {
		a.line("Forgot passphrase?", "Use", "envkey accounts recover", "for recovery options.")
		return fmt.Errorf("Invalid passphrase.")
	}
	if !res.Success {
		return actionFailure(res, "There was a problem unlocking EnvKey.")
	}
	if res.State != nil && res.State.Locked {
		return fmt.Errorf("There was a problem unlocking EnvKey.")
	}
	a.line("EnvKey is now unlocked.")
	return a.succeed()
}

// --- device settings ------------------------------------------------------

// runAccountsSetPassphrase mirrors accounts_cmd/set_passphrase.ts.
func (a *app) runAccountsSetPassphrase(remove bool) error {
	s, err := a.initCore(false)
	if err != nil {
		return err
	}
	if remove {
		if !s.state.RequiresPassphrase {
			a.line("You don't have a passphrase set.")
			return a.succeed()
		}
		var required []coreproc.Auth
		for _, acct := range appxSortedAccounts(s.state) {
			if acct.RequiresPassphrase {
				required = append(required, acct)
			}
		}
		if len(required) == 1 {
			a.line("You can't remove your passphrase because " + required[0].OrgName + " requires one.")
			return a.succeed()
		}
		if len(required) > 1 {
			names := make([]string, len(required))
			for i, acct := range required {
				names[i] = acct.OrgName
			}
			a.line("You can't remove your passphrase because these orgs require one: " + strings.Join(names, ", "))
			return a.succeed()
		}

		res, err := s.dispatch(coreproc.Action{Type: "envkey/client/CLEAR_DEVICE_PASSPHRASE"})
		if err != nil {
			return err
		}
		if !res.Success {
			return actionFailure(res, "Oops, there was a problem removing your passphrase.")
		}
		hadLockout := s.state.LockoutMs != nil && *s.state.LockoutMs != 0
		if hadLockout {
			res, err = s.dispatch(coreproc.Action{Type: "envkey/client/CLEAR_DEVICE_LOCKOUT"})
			if err != nil {
				return err
			}
			if !res.Success {
				return actionFailure(res, "Oops, there was a problem removing your lockout.")
			}
		}
		removed := "Your device passphrase has been removed."
		if hadLockout {
			removed = "Your device passphrase and lockout have been removed."
		}
		a.line(removed)
		if res.State != nil {
			a.printDeviceSettings(res.State)
		}
		return a.succeed()
	}

	passphrase, err := a.appxPromptNewPassphrase("Set a passphrase for this device. Min 10 characters:")
	if err != nil {
		return err
	}
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/SET_DEVICE_PASSPHRASE",
		Payload: map[string]any{"passphrase": passphrase},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return fmt.Errorf("Oops, there was a problem setting your passphrase.")
	}
	a.line("Passphrase set.")
	a.line("")
	if res.State != nil {
		a.printDeviceSettings(res.State)
	}
	return a.succeed()
}

// runAccountsSetLockout mirrors accounts_cmd/set_lockout.ts.
func (a *app) runAccountsSetLockout(minutesArg string, remove bool) error {
	if remove && minutesArg != "" {
		return fmt.Errorf("Arguments minutes and remove are mutually exclusive")
	}
	if minutesArg == "" && !remove {
		// TS prompts for the minutes when no argument was given.
		n, perr := a.envsPromptNumber("Minutes of inactivity before lockout:")
		if perr != nil {
			return perr
		}
		minutesArg = strconv.Itoa(n)
	}
	s, err := a.initCore(false)
	if err != nil {
		return err
	}
	var requiring []coreproc.Auth
	for _, acct := range appxSortedAccounts(s.state) {
		if acct.RequiresLockout {
			requiring = append(requiring, acct)
		}
	}

	if remove {
		if s.state.LockoutMs == nil || *s.state.LockoutMs == 0 {
			a.line("You don't have a lockout set.")
			return a.succeed()
		}
		if len(requiring) == 1 {
			return fmt.Errorf("You can't remove the lockout because %s requires one.", requiring[0].OrgName)
		}
		if len(requiring) > 1 {
			names := make([]string, len(requiring))
			for i, acct := range requiring {
				names[i] = acct.OrgName
			}
			return fmt.Errorf("You can't remove the lockout because these orgs require one: %s", strings.Join(names, ", "))
		}
		res, err := s.dispatch(coreproc.Action{Type: "envkey/client/CLEAR_DEVICE_LOCKOUT"})
		if err != nil {
			return err
		}
		if !res.Success {
			return actionFailure(res, "There was a problem removing the lockout.")
		}
		a.line("Lockout removed.")
		if res.State != nil {
			a.printDeviceSettings(res.State)
		}
		return a.succeed()
	}

	if err := a.appxEnsurePassphrase(s); err != nil {
		return err
	}

	lowestMaxMs := int64(-1)
	for _, acct := range requiring {
		if acct.LockoutMs > 0 && (lowestMaxMs < 0 || acct.LockoutMs < lowestMaxMs) {
			lowestMaxMs = acct.LockoutMs
		}
	}

	minutes := int64(0)
	if minutesArg != "" {
		parsed, err := strconv.ParseInt(strings.TrimSpace(minutesArg), 10, 64)
		if err != nil {
			return fmt.Errorf("Invalid minutes")
		}
		minutes = parsed
	} else {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		initial := int64(120)
		if lowestMaxMs >= 0 && lowestMaxMs/1000/60 < initial {
			initial = lowestMaxMs / 1000 / 60
		}
		answer, err := p.Text("Minutes of inactivity before lockout:", strconv.FormatInt(initial, 10))
		if err != nil {
			return err
		}
		parsed, parseErr := strconv.ParseInt(strings.TrimSpace(answer), 10, 64)
		if parseErr != nil {
			return fmt.Errorf("Invalid minutes")
		}
		minutes = parsed
	}
	lockoutMs := minutes * 60 * 1000

	if lowestMaxMs >= 0 && lockoutMs > lowestMaxMs {
		minMinutes := lowestMaxMs / 1000 / 60
		var atMin []string
		for _, acct := range appxSortedAccounts(s.state) {
			if acct.LockoutMs > 0 && acct.LockoutMs == lowestMaxMs {
				atMin = append(atMin, acct.OrgName)
			}
		}
		if len(atMin) == 1 {
			a.line(fmt.Sprintf("You can't set a lockout of %d minutes because %s requires a lockout of less than %d minutes.",
				minutes, atMin[0], minMinutes))
			return a.succeed()
		}
		a.line(fmt.Sprintf("You can't  set a lockout of %d minutes because these orgs require a lockout of less than %d minutes: %s",
			minutes, minMinutes, strings.Join(atMin, ", ")))
		return a.succeed()
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/SET_DEVICE_LOCKOUT",
		Payload: map[string]any{"lockoutMs": lockoutMs},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return fmt.Errorf("There was a problem setting the lockout.")
	}
	a.line("Lockout set.")
	if res.State != nil {
		a.printDeviceSettings(res.State)
	}
	return a.succeed()
}

// runAccountsSetDefaultDeviceName mirrors
// accounts_cmd/set_default_device_name.ts.
func (a *app) runAccountsSetDefaultDeviceName(name string) error {
	s, err := a.initCore(false)
	if err != nil {
		return err
	}
	if name == "" {
		p, err := a.prompter()
		if err != nil {
			return err
		}
		name, err = p.Text("Default device name:", "")
		if err != nil {
			return err
		}
	}
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/SET_DEFAULT_DEVICE_NAME",
		Payload: map[string]any{"name": name},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return fmt.Errorf("Oops, there was a problem setting your default device name.")
	}
	a.line("Default device name set.")
	if res.State != nil {
		a.printDeviceSettings(res.State)
	}
	return a.succeed()
}

// runAccountsSetDefault mirrors accounts_cmd/set_default.ts.
func (a *app) runAccountsSetDefault(accountArg string) error {
	s, err := a.initCore(false)
	if err != nil {
		return err
	}
	accounts := appxSortedAccounts(s.state)
	if len(accounts) == 0 {
		a.printNoAccountsHelp()
		return a.succeed()
	}

	target := accountArg
	if target == "" {
		target = a.account
	}
	var auth *coreproc.Auth
	if target != "" {
		auth = appxAuthFromEmail(s.state, target, "", accounts)
	}
	if auth == nil {
		if len(accounts) == 1 && target == "" {
			copy := accounts[0]
			auth = &copy
		} else {
			auth, err = a.appxChooseAccount(s.state, true, false, accounts)
			if err != nil {
				return err
			}
		}
	}
	if auth == nil {
		if a.appxIfAutoFail("No accounts are available") {
			return nil
		}
		fmt.Fprintln(a.err, "No accounts are available")
		return nil
	}

	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/SELECT_DEFAULT_ACCOUNT",
		Payload: map[string]any{"accountId": auth.UserID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Failed setting the default account.")
	}
	if res.State != nil {
		a.listAccounts(res.State)
	} else {
		a.listAccounts(s.state)
	}
	return a.succeed()
}

// runAccountsForget mirrors accounts_cmd/forget.ts.
func (a *app) runAccountsForget() error {
	s, err := a.initCore(false)
	if err != nil {
		return err
	}
	account, err := a.appxChooseAccount(s.state, false, false, appxSortedAccounts(s.state))
	if err != nil {
		return err
	}
	if account == nil {
		if a.appxIfAutoFail("No accounts are available") {
			return nil
		}
		fmt.Fprintln(a.err, "No accounts are available")
		return nil
	}

	a.line(fmt.Sprintf("\nYou won't be able to sign in to %s again on this device without a new invitation.\n", account.OrgName))
	p, err := a.prompter()
	if err != nil {
		return err
	}
	confirm, err := p.Confirm("Are you sure you want to forget this account?", false)
	if err != nil {
		return err
	}
	if !confirm {
		a.line("Aborted.")
		return a.succeed()
	}

	s.client.AccountID = account.UserID
	res, err := s.dispatch(coreproc.Action{
		Type:    "envkey/client/FORGET_DEVICE",
		Payload: map[string]any{"accountId": account.UserID},
	})
	if err != nil {
		return err
	}
	if !res.Success {
		return actionFailure(res, "Forgetting the account failed.")
	}
	a.line("The account was forgotten.")
	return a.succeed()
}
