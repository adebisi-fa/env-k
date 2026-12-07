package coreproc

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/envkey/envkey/public/app/client/cli-go/internal/state"
)

// CLIVersion is the frozen oracle version the CLI reports to the core
// process and to the desktop shell (`--version`, `/alive`). The Go binary is a
// drop-in replacement for 2.5.0 behavior.
//
// It is a var, not a const, so release builds can stamp it with
// `-ldflags -X .../internal/coreproc.CLIVersion=<ver>`. The literal below
// stays the single source of the release version:
// scripts/release/build_cli_artifacts.sh parses it, and the release workflow
// derives artifact names from it.
var CLIVersion = "2.5.0"

// Action is Client.Action.ClientAction / Api.Action.EnvkeyAction.
type Action struct {
	Type    string `json:"type"`
	Payload any    `json:"payload,omitempty"`
}

// DispatchResult is Client.CoreDispatchResult plus the HTTP status. The Go
// client refreshes state with GET /state after a successful dispatch instead of
// applying the returned RFC-6902 patch: the server's state is the same
// canonical merge the TS CLI reaches, and this avoids reimplementing a JSON
// patch engine in the read layer.
type DispatchResult struct {
	Success      bool
	ResultAction json.RawMessage
	State        *State
	Status       int
	// ErrorReason is the top-level errorReason on non-200 bodies (the core's
	// error middleware uses this shape). TS's logAndExitIfActionFailed reads it
	// after resultAction.payload.errorReason.
	ErrorReason string
}

// Client is one CLI process's core-process connection. clientId is ephemeral
// and unique per process (types/client/index.ts clientId).
type Client struct {
	BaseURL   string
	ClientID  string
	AccountID string
	Token     string
	HTTP      *http.Client
}

// New reads the TS device key from configDir and derives the UA token.
func New(configDir string, keyringStore state.Keyring) (*Client, error) {
	dk, err := state.LoadDeviceKey(configDir, keyringStore)
	if err != nil {
		return nil, err
	}
	token, err := EncryptedAuthToken(dk.Auth)
	if err != nil {
		return nil, err
	}
	return &Client{
		BaseURL:  DefaultPorts().MainURL(),
		ClientID: newUUID(),
		Token:    token,
		HTTP:     &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// Alive mirrors isAlive: status port first, then main port. A custom BaseURL
// (tests) is probed directly instead of the configured ports.
func (c *Client) Alive() bool {
	ports := DefaultPorts()
	if c.BaseURL != ports.MainURL() {
		res, err := c.HTTP.Get(c.BaseURL + "/alive")
		if err != nil {
			return false
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode == http.StatusOK
	}
	for _, port := range []int{ports.Status, ports.Main} {
		res, err := c.HTTP.Get("http://localhost:" + strconv.Itoa(port) + "/alive")
		if err != nil {
			continue
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode == http.StatusOK {
			return true
		}
	}
	return false
}

// FetchState calls GET /state for the currently selected account.
func (c *Client) FetchState() (*State, error) {
	q := url.Values{}
	q.Set("clientId", c.ClientID)
	if c.AccountID != "" {
		q.Set("accountIdOrCliKey", c.AccountID)
	}
	req, err := http.NewRequest(http.MethodGet, c.BaseURL+"/state?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent(c.Token))

	body, status, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching EnvKey state: %w", err)
	}
	if status != http.StatusOK {
		return nil, httpError(status, body)
	}
	var st State
	if err := json.Unmarshal(body, &st); err != nil {
		return nil, fmt.Errorf("parsing EnvKey state: %w", err)
	}
	if st.Graph == nil {
		st.Graph = Graph{}
	}
	if st.DeletedGraph == nil {
		st.DeletedGraph = Graph{}
	}
	return &st, nil
}

// Dispatch posts one action, then re-fetches canonical state on success.
func (c *Client) Dispatch(action Action) (*DispatchResult, error) {
	payload := struct {
		Action  Action      `json:"action"`
		Context DispatchCtx `json:"context"`
		Return  bool        `json:"returnFullState"`
	}{
		Action: action,
		Context: DispatchCtx{
			Client: ClientParams{
				ClientName:    "cli",
				ClientVersion: CLIVersion,
			},
			AccountIDOrCLIKey: c.AccountID,
			ClientID:          c.ClientID,
		},
		Return: false,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, c.BaseURL+"/action", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", UserAgent(c.Token))

	respBody, status, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("dispatching %s: %w", action.Type, err)
	}
	res := &DispatchResult{Status: status}
	if status != http.StatusOK {
		// TS coreMethodJson parses the JSON body on any status and appends
		// `status`; dispatch never treats HTTP status as a transport error.
		// Keep the body's top-level errorReason (500 middleware) so
		// logAndExitIfActionFailed renders message + reason/status, not raw HTTP.
		var body struct {
			ErrorReason string `json:"errorReason"`
		}
		_ = json.Unmarshal(respBody, &body)
		res.ErrorReason = body.ErrorReason
		return res, nil
	}
	var decoded struct {
		Success      bool            `json:"success"`
		ResultAction json.RawMessage `json:"resultAction"`
	}
	if err := json.Unmarshal(respBody, &decoded); err != nil {
		return res, fmt.Errorf("parsing action response: %w", err)
	}
	res.Success = decoded.Success
	res.ResultAction = decoded.ResultAction
	if !res.Success {
		return res, nil
	}
	st, err := c.FetchState()
	if err != nil {
		return res, err
	}
	res.State = st
	return res, nil
}

// DispatchCtx is Client.Context.
type DispatchCtx struct {
	Client            ClientParams `json:"client"`
	AccountIDOrCLIKey string       `json:"accountIdOrCliKey,omitempty"`
	ClientID          string       `json:"clientId"`
}

// ClientParams is Client.ClientParams<"cli">.
type ClientParams struct {
	ClientName    string `json:"clientName"`
	ClientVersion string `json:"clientVersion"`
}

func (c *Client) do(req *http.Request) (body []byte, status int, err error) {
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	body, err = io.ReadAll(res.Body)
	if err != nil {
		return nil, res.StatusCode, err
	}
	return body, res.StatusCode, nil
}

// HTTPError is a non-200 core-process response.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("core process returned HTTP %d", e.Status)
}

func httpError(status int, body []byte) *HTTPError {
	var parsed struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	msg := parsed.Error
	if msg == "" {
		msg = string(bytes.TrimSpace(body))
	}
	return &HTTPError{Status: status, Message: msg}
}

// FailureReason mirrors lib/args.ts logAndExitIfActionFailed's error pick.
func (r *DispatchResult) FailureReason() string {
	var action struct {
		Payload struct {
			ErrorReason string          `json:"errorReason"`
			Error       json.RawMessage `json:"error"`
			Status      json.RawMessage `json:"status"`
		} `json:"payload"`
		ErrorReason string          `json:"errorReason"`
		Status      json.RawMessage `json:"status"`
	}
	if len(r.ResultAction) > 0 {
		_ = json.Unmarshal(r.ResultAction, &action)
	}
	if action.Payload.ErrorReason != "" {
		return action.Payload.ErrorReason
	}
	if r.ErrorReason != "" {
		return r.ErrorReason
	}
	if action.ErrorReason != "" {
		return action.ErrorReason
	}
	if msg := rawErrorString(action.Payload.Error); msg != "" {
		return msg
	}
	if len(action.Payload.Status) > 0 && string(action.Payload.Status) != "null" {
		return string(action.Payload.Status)
	}
	if len(action.Status) > 0 && string(action.Status) != "null" {
		return string(action.Status)
	}
	if r.Status != 0 && r.Status != http.StatusOK {
		return fmt.Sprintf("%d", r.Status)
	}
	return ""
}

func rawErrorString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return obj.Message
	}
	return ""
}

// newUUID returns a random RFC-4122 v4 UUID.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00000000-0000-4000-8000-000000000000"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	var dst [36]byte
	hex.Encode(dst[0:8], b[0:4])
	dst[8] = '-'
	hex.Encode(dst[9:13], b[4:6])
	dst[13] = '-'
	hex.Encode(dst[14:18], b[6:8])
	dst[18] = '-'
	hex.Encode(dst[19:23], b[8:10])
	dst[23] = '-'
	hex.Encode(dst[24:36], b[10:16])
	return string(dst[:])
}
