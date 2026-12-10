package coreproc

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/state"
)

// Lifecycle timeouts copied from the TS clients:
//   - isAlive() request timeout: 10 s (core_proc/index.ts);
//   - stop request timeout: 2 s, then poll death for up to 7 s every 20 ms;
//   - start poll: 200 ms interval; the desktop shell bounds the wait at 60 s.
const (
	AliveTimeout     = 10 * time.Second
	StopTimeout      = 2 * time.Second
	StopMaxWait      = 7 * time.Second
	StopPollInterval = 20 * time.Millisecond
	StartPollPeriod  = 200 * time.Millisecond
	StartTimeout     = 60 * time.Second
)

// IsAlive mirrors the TS isAlive: probe the status port first, then the main
// port. Alive means a 200 JSON body with a non-empty cliVersion. The second
// return is that version.
func IsAlive() (string, bool) {
	ports := DefaultPorts()
	for _, port := range []int{ports.Status, ports.Main} {
		if version, ok := aliveAt(port, AliveTimeout); ok {
			return version, true
		}
	}
	return "", false
}

// StopCore mirrors the TS stop(): GET /stop on the main port, then poll
// /alive every 20 ms until the process is gone, giving up after 7 s. It
// returns true iff the core process answered and then died. The request
// carries the CLI UA token, which token-mode cores accept (a browser cannot
// set User-Agent, so origin pinning still only applies to browsers).
func StopCore(configDir string, keyring state.Keyring) bool {
	client := &http.Client{Timeout: StopTimeout}
	req, err := http.NewRequest(http.MethodGet, DefaultPorts().MainURL()+"/stop", nil)
	if err != nil {
		return false
	}
	if dk, err := state.LoadDeviceKey(configDir, keyring); err == nil {
		if token, err := EncryptedAuthToken(dk.Auth); err == nil {
			req.Header.Set("User-Agent", UserAgent(token))
		}
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false
	}

	start := time.Now()
	for {
		if _, alive := isAliveWith(StartPollPeriod); !alive {
			return true
		}
		if time.Since(start) > StopMaxWait {
			return false
		}
		time.Sleep(StopPollInterval)
	}
}

// WaitForAlive polls /alive every 200 ms until a core process answers or the
// timeout expires.
func WaitForAlive(timeout time.Duration) (string, bool) {
	deadline := time.Now().Add(timeout)
	for {
		if version, ok := isAliveWith(StartPollPeriod); ok {
			return version, true
		}
		if time.Now().After(deadline) {
			return "", false
		}
		time.Sleep(StartPollPeriod)
	}
}

func isAliveWith(timeout time.Duration) (string, bool) {
	ports := DefaultPorts()
	for _, port := range []int{ports.Status, ports.Main} {
		if version, ok := aliveAt(port, timeout); ok {
			return version, true
		}
	}
	return "", false
}

func aliveAt(port int, timeout time.Duration) (string, bool) {
	client := &http.Client{Timeout: timeout}
	res, err := client.Get("http://localhost:" + strconv.Itoa(port) + "/alive")
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", false
	}
	var body struct {
		CLIVersion string `json:"cliVersion"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return "", false
	}
	if body.CLIVersion == "" {
		return "", false
	}
	return body.CLIVersion, true
}

// VersionIsOlder mirrors the TS `semver.valid(alive) && semver.gt(cliVersion,
// alive)` guard in startCore: true iff running is valid semver and strictly
// older than own. Missing components pad with zeros ("2.5" == "2.5.0").
// Unparseable running versions are never older, so they are adopted (the TS
// semver.valid guard). Prerelease/build suffixes are dropped like the desktop
// shell's version.rs (known divergence: a prerelease of the same version is
// adopted instead of replaced).
func VersionIsOlder(running, own string) bool {
	r, ok := versionTuple(running)
	if !ok {
		return false
	}
	o, ok := versionTuple(own)
	if !ok {
		return false
	}
	n := len(r)
	if len(o) > n {
		n = len(o)
	}
	for i := 0; i < n; i++ {
		var rv, ov uint64
		if i < len(r) {
			rv = r[i]
		}
		if i < len(o) {
			ov = o[i]
		}
		if rv != ov {
			return rv < ov
		}
	}
	return false
}

func versionTuple(version string) ([]uint64, bool) {
	core := version
	for i, c := range version {
		if c == '-' || c == '+' {
			core = version[:i]
			break
		}
	}
	if core == "" {
		return nil, false
	}
	parts := make([]uint64, 0, 3)
	for _, part := range strings.Split(core, ".") {
		if part == "" {
			return nil, false
		}
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return nil, false
		}
		parts = append(parts, n)
	}
	return parts, len(parts) > 0
}
