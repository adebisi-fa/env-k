package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// UserAuth is the persisted subset of Client.ClientUserAuth that identity
// display needs. The session token is kept only to report signed-in status.
type UserAuth struct {
	Type       string `json:"type"`
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	UserID     string `json:"userId"`
	OrgID      string `json:"orgId"`
	OrgName    string `json:"orgName"`
	HostURL    string `json:"hostUrl"`
	Email      string `json:"email"`
	Token      string `json:"token,omitempty"`
}

// State is the persisted part of the TS client state that the Go CLI reads.
// Only the fields needed today are modelled; unknown fields are ignored.
type State struct {
	OrgUserAccounts   map[string]UserAuth `json:"orgUserAccounts"`
	DefaultAccountID  string              `json:"defaultAccountId"`
	DefaultDeviceName string              `json:"defaultDeviceName"`
}

// Identity is the whoami view of one account.
type Identity struct {
	UserID     string
	OrgID      string
	OrgName    string
	Email      string
	DeviceID   string
	DeviceName string
	HostURL    string
	SignedIn   bool
}

// ErrLocked mirrors file_store.ts's locked-device behavior: without the
// plaintext device key the encrypted local state cannot be read.
var ErrLocked = errors.New("EnvKey is locked. Please run `envkey unlock` then try again.")

// ErrNoAccounts means state exists but holds no org-user account.
var ErrNoAccounts = errors.New("no EnvKey accounts are stored on this device")

// Load reads the TS CLI's persisted state through the device key.
func Load(dir string, keyringStore Keyring) (*State, error) {
	dk, err := LoadDeviceKey(dir, keyringStore)
	if err != nil {
		return nil, err
	}
	return loadWithDeviceKey(dir, dk)
}

func loadWithDeviceKey(dir string, dk *DeviceKey) (*State, error) {
	if dk.Key == "" {
		return nil, ErrLocked
	}

	raw, err := os.ReadFile(FileStorePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoState
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", FileStorePath(dir), err)
	}

	var store map[string]crypto.EncryptedData
	if err := json.Unmarshal(raw, &store); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", FileStorePath(dir), err)
	}
	encrypted, ok := store[LocalStateKey]
	if !ok {
		return nil, fmt.Errorf("%s has no %q entry", FileStorePath(dir), LocalStateKey)
	}

	plain, err := crypto.DecryptSymmetric(&encrypted, []byte(dk.Key))
	if err != nil {
		return nil, fmt.Errorf("decrypting %q (device key mismatch?): %w", LocalStateKey, err)
	}
	var st State
	if err := json.Unmarshal(plain, &st); err != nil {
		return nil, fmt.Errorf("parsing decrypted %q: %w", LocalStateKey, err)
	}
	return &st, nil
}

// WriteLocalState persists value the way file_store.ts does: encrypt
// JSON(value) with the device key's symmetric key and store the
// Crypto.EncryptedData envelope under the "local-state" key of the conf
// file store. Other keys in the file (none today) are preserved, and the file
// is replaced atomically so a crash cannot leave a truncated store.
func WriteLocalState(dir string, dk *DeviceKey, value any) error {
	if dk == nil || dk.Key == "" {
		return ErrLocked
	}
	plain, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encoding local state: %w", err)
	}
	return WriteLocalStateBytes(dir, dk, plain)
}

// WriteLocalStateBytes is WriteLocalState for an already-encoded JSON state.
// The core process marshals its snapshot while holding the state lock (the
// maps are mutated in place by actions) and passes the bytes here, so the
// shared state is never read outside that lock.
func WriteLocalStateBytes(dir string, dk *DeviceKey, plain []byte) error {
	if dk == nil || dk.Key == "" {
		return ErrLocked
	}
	encrypted, err := json.Marshal(crypto.EncryptSymmetric(plain, []byte(dk.Key)))
	if err != nil {
		return fmt.Errorf("encoding encrypted local state: %w", err)
	}

	path := FileStorePath(dir)
	store := map[string]json.RawMessage{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &store); err != nil {
			return fmt.Errorf("parsing %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	store[LocalStateKey] = encrypted

	out, err := json.MarshalIndent(store, "", "\t")
	if err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, FileStoreName+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temp file store: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return fmt.Errorf("writing temp file store: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod temp file store: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp file store: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	return nil
}

// Identity selects the account the TS CLI would use for a non-interactive
// command: --account (email or userId, disambiguated by --org), then
// defaultAccountId, then the only signed-in account, then the only stored
// account. Mirrors authenticate()/authFromEmail() in
// public/app/client/cli/src/lib/auth.ts.
func (s *State) Identity(account, org string) (*Identity, error) {
	account = strings.TrimSpace(account)
	org = strings.TrimSpace(org)

	var chosen UserAuth
	switch {
	case account != "":
		candidates := s.accountsMatching(account)
		switch len(candidates) {
		case 0:
			return nil, fmt.Errorf("no account matching %q on this device", account)
		case 1:
			chosen = candidates[0]
		default:
			if org == "" {
				return nil, fmt.Errorf(
					"multiple accounts match %q (%s); pass --org or a userId",
					account, strings.Join(accountOrgLabels(candidates), ", "),
				)
			}
			var orgMatches []UserAuth
			for _, candidate := range candidates {
				if strings.EqualFold(candidate.OrgName, org) {
					orgMatches = append(orgMatches, candidate)
				}
			}
			if len(orgMatches) != 1 {
				return nil, fmt.Errorf("no single account matching %q in org %q", account, org)
			}
			chosen = orgMatches[0]
		}
	case s.DefaultAccountID != "":
		auth, ok := s.OrgUserAccounts[s.DefaultAccountID]
		if !ok {
			return nil, fmt.Errorf("default account %q is not present in local state", s.DefaultAccountID)
		}
		chosen = auth
	default:
		signedIn := s.signedInAccounts()
		switch {
		case len(signedIn) == 1:
			chosen = signedIn[0]
		case len(s.OrgUserAccounts) == 0:
			return nil, ErrNoAccounts
		case len(s.OrgUserAccounts) == 1:
			for _, auth := range s.OrgUserAccounts {
				chosen = auth
			}
		default:
			return nil, fmt.Errorf(
				"multiple accounts are stored on this device (%s); pass --account <email|userId>",
				strings.Join(s.accountLabels(), ", "),
			)
		}
	}

	if chosen.UserID == "" {
		return nil, errors.New("account entry has no userId")
	}
	return &Identity{
		UserID:     chosen.UserID,
		OrgID:      chosen.OrgID,
		OrgName:    chosen.OrgName,
		Email:      chosen.Email,
		DeviceID:   chosen.DeviceID,
		DeviceName: chosen.DeviceName,
		HostURL:    chosen.HostURL,
		SignedIn:   chosen.Token != "",
	}, nil
}

func (s *State) accountsMatching(account string) []UserAuth {
	matches := make([]UserAuth, 0, 1)
	for _, auth := range s.OrgUserAccounts {
		if strings.EqualFold(auth.Email, account) || auth.UserID == account {
			matches = append(matches, auth)
		}
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].UserID < matches[j].UserID })
	return matches
}

func (s *State) signedInAccounts() []UserAuth {
	signedIn := make([]UserAuth, 0, len(s.OrgUserAccounts))
	for _, auth := range s.OrgUserAccounts {
		if auth.Token != "" {
			signedIn = append(signedIn, auth)
		}
	}
	sort.Slice(signedIn, func(i, j int) bool { return signedIn[i].UserID < signedIn[j].UserID })
	return signedIn
}

func accountOrgLabels(accounts []UserAuth) []string {
	labels := make([]string, 0, len(accounts))
	for _, auth := range accounts {
		label := auth.OrgName
		if label == "" {
			label = auth.UserID
		}
		labels = append(labels, label)
	}
	return labels
}

func (s *State) accountLabels() []string {
	labels := make([]string, 0, len(s.OrgUserAccounts))
	for _, auth := range s.OrgUserAccounts {
		label := auth.Email
		if label == "" {
			label = auth.UserID
		}
		labels = append(labels, label)
	}
	sort.Strings(labels)
	return labels
}
