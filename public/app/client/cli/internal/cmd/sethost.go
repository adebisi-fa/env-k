package cmd

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/envkey/envkey/public/app/client/cli/internal/cliout"
	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

// runAccountsSetHost repoints stored org accounts at a different API host.
// This is a fork addition: it is the client-side half of moving a deployment
// from the TypeScript community API to the Go envk-server without re-onboarding
// devices. Identity material (device key, account privkey, token, ids, trust
// roots) is preserved; only the origin changes and cached remote state clears.
func (a *app) runAccountsSetHost(rawHost string, all bool, from string) error {
	host, err := coreproc.NormalizeHost(rawHost)
	if err != nil {
		return err
	}
	if !all && from != "" {
		return errors.New("--from requires --all")
	}
	if all && (a.account != "" || a.org != "") {
		return errors.New("--all cannot be combined with --account or --org")
	}
	fromHost := ""
	if from != "" {
		if fromHost, err = coreproc.NormalizeHost(from); err != nil {
			return fmt.Errorf("--from: %w", err)
		}
	}

	s, err := a.initCore(false)
	if err != nil {
		return err
	}

	var targets []coreproc.Auth
	if all {
		for _, acct := range appxSortedAccounts(s.state) {
			if fromHost != "" && acct.HostURL != fromHost {
				continue
			}
			targets = append(targets, acct)
		}
		if len(targets) == 0 {
			return errors.New("no accounts match the requested host")
		}
	} else {
		auth, err := selectAccount(s.state, a.account, a.org)
		if err != nil {
			return err
		}
		targets = []coreproc.Auth{*auth}
	}

	type result struct {
		accountID  string
		orgName    string
		email      string
		oldHostURL string
		hostURL    string
		changed    bool
	}
	var results []result
	for _, acct := range targets {
		s.client.AccountID = acct.UserID
		res, err := s.client.Dispatch(coreproc.Action{
			Type: "envkey/client/SET_ACCOUNT_HOST",
			Payload: map[string]any{
				"accountId": acct.UserID,
				"hostUrl":   host,
			},
		})
		if err != nil {
			return fmt.Errorf("updating %s: %w", acct.OrgName, err)
		}
		if !res.Success {
			return fmt.Errorf("updating %s: %s", acct.OrgName, res.FailureReason())
		}
		var action struct {
			Payload struct {
				AccountID  string `json:"accountId"`
				OrgName    string `json:"orgName"`
				OldHostURL string `json:"oldHostUrl"`
				HostURL    string `json:"hostUrl"`
				Changed    bool   `json:"changed"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(res.ResultAction, &action); err != nil {
			return err
		}
		results = append(results, result{
			accountID:  action.Payload.AccountID,
			orgName:    action.Payload.OrgName,
			email:      acct.Email,
			oldHostURL: action.Payload.OldHostURL,
			hostURL:    action.Payload.HostURL,
			changed:    action.Payload.Changed,
		})
	}

	if a.auto() {
		updated := make([]cliout.Object, 0, len(results))
		for _, r := range results {
			updated = append(updated, cliout.Object{
				{Key: "userId", Value: r.accountID},
				{Key: "orgName", Value: r.orgName},
				{Key: "email", Value: r.email},
				{Key: "oldHostUrl", Value: r.oldHostURL},
				{Key: "hostUrl", Value: r.hostURL},
				{Key: "changed", Value: r.changed},
			})
		}
		return a.writeOut(cliout.Object{{Key: "updated", Value: updated}})
	}
	for _, r := range results {
		if !r.changed {
			a.line(fmt.Sprintf("%s: already on %s", r.orgName, r.hostURL))
			continue
		}
		a.line(fmt.Sprintf("%s: %s -> %s", r.orgName, r.oldHostURL, r.hostURL))
	}
	return nil
}
