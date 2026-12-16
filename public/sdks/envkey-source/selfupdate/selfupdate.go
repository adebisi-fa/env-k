// Package selfupdate implements the shared check/confirm/install flow for the
// two CLI-managed binaries (envk and envk-source).
//
// It deliberately delegates the actual install to the official installer
// script: that script owns platform detection, minisign verification, and the
// canonical install paths. This package only resolves the newest release,
// tells the user what will happen, and waits for consent.
package selfupdate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Repo is the fork whose releases are checked.
const Repo = "adebisi-fa/env-k"

// Options describes one component's upgrade surface.
type Options struct {
	// Component is the human name, e.g. "envk CLI".
	Component string
	// TagPrefix is the release tag prefix, e.g. "cli-v" or "source-v".
	TagPrefix string
	// CurrentVersion is the installed version.
	CurrentVersion string
	// VersionURLEnv optionally points at a plain-text version endpoint (the
	// same mirror hook the installers use). Empty falls back to VersionURL,
	// then the GitHub release list.
	VersionURLEnv string
	// VersionURL is the component's plain-text pointer file, e.g.
	// https://env-k.dev/cli/version.txt. Upgrades prefer it over the GitHub
	// API for the same reason the installers do: unauthenticated API calls
	// are limited to 60/hour per IP and shared networks exhaust that.
	VersionURL string
	// VersionEnv is the installer variable to pin, e.g. ENVKEY_CLI_VERSION.
	VersionEnv string
	// InstallDirEnv is the installer variable that overrides the install
	// directory (e.g. ENVKEY_CLI_INSTALL_DIR). When the environment sets it,
	// the upgrade installs there; otherwise the installer's default
	// (~/.local/bin) is used.
	InstallDirEnv string
	// LegacyDir overrides the directory the running binary lives in (default:
	// the directory of the running executable). After a successful install
	// into a different directory, BinaryName and AliasName are removed from
	// it so an upgrade re-aligns to the configured/default install dir.
	LegacyDir string
	// BinaryName and AliasName are the installed file names removed from a
	// legacy directory when the upgrade installed elsewhere (e.g. "envk",
	// "envkey"). Windows ".exe" is appended automatically.
	BinaryName string
	AliasName  string
	// InstallerURL is the official installer.
	InstallerURL string
	// InstallerURLEnv optionally overrides InstallerURL (tests/mirrors).
	InstallerURLEnv string

	Check bool
	Yes   bool
	// Auto is true in --json mode; an upgrade then requires --yes because a
	// prompt would corrupt machine output.
	Auto bool

	In  io.Reader
	Out io.Writer
	Err io.Writer

	// DoneMessage is printed after a successful install.
	DoneMessage string
}

// Run checks, prompts, and installs when the user agrees.
func Run(ctx context.Context, o Options) error {
	if o.In == nil {
		o.In = os.Stdin
	}
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Err == nil {
		o.Err = os.Stderr
	}
	if o.InstallerURL == "" {
		return errors.New("selfupdate: installer URL is required")
	}

	latest, err := latestVersion(ctx, o)
	if err != nil {
		return err
	}
	if !IsNewer(o.CurrentVersion, latest) {
		fmt.Fprintf(o.Out, "%s %s is up to date (latest %s%s).\n",
			o.Component, o.CurrentVersion, o.TagPrefix, latest)
		return nil
	}

	releaseURL := fmt.Sprintf("https://github.com/%s/releases/tag/%s%s", Repo, o.TagPrefix, latest)
	fmt.Fprintf(o.Out, "%s %s is installed; %s%s is the latest release.\n",
		o.Component, o.CurrentVersion, o.TagPrefix, latest)
	fmt.Fprintf(o.Out, "Release: %s\n", releaseURL)

	if o.Check {
		return nil
	}
	if o.Auto && !o.Yes {
		return errors.New("upgrade requires --yes in auto/JSON mode")
	}
	if !o.Yes {
		fmt.Fprint(o.Out, "Upgrade now? [y/N] ")
		line, err := bufio.NewReader(o.In).ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
		default:
			fmt.Fprintln(o.Out, "Upgrade cancelled.")
			return nil
		}
	}

	installerURL := o.InstallerURL
	if o.InstallerURLEnv != "" {
		if override := strings.TrimSpace(os.Getenv(o.InstallerURLEnv)); override != "" {
			installerURL = override
		}
	}
	// Where this upgrade will land: the configured override when set, else the
	// installer default (~/.local/bin). The installer reads the same variable
	// from the inherited environment.
	targetDir := targetInstallDir(o.InstallDirEnv)
	legacyDir := o.LegacyDir
	if legacyDir == "" {
		legacyDir = InstallerDir()
	}
	fmt.Fprintf(o.Err, "Running the signed installer for %s %s...\n", o.Component, latest)
	env := os.Environ()
	env = appendFilteredEnv(env, o.VersionEnv, latest)
	if err := runInstaller(ctx, installerURL, env, o.In, o.Out, o.Err); err != nil {
		return err
	}
	// Upgrades re-align the install to the configured/default directory. If
	// the old copy lived elsewhere (e.g. an old ~/bin install), remove it so
	// it cannot shadow the new one.
	removed, notes := cleanupLegacyInstall(legacyDir, targetDir, o.BinaryName, o.AliasName)
	for _, note := range notes {
		fmt.Fprintf(o.Err, "Note: %s\n", note)
	}
	for _, path := range removed {
		fmt.Fprintf(o.Out, "Removed the legacy install at %s.\n", path)
	}
	if o.DoneMessage != "" {
		fmt.Fprintln(o.Out, o.DoneMessage)
	}
	return nil
}

// targetInstallDir is where the installer will write: the configured override
// from installDirEnv, else the installer's default ($HOME/.local/bin).
func targetInstallDir(installDirEnv string) string {
	if installDirEnv != "" {
		if dir := strings.TrimSpace(os.Getenv(installDirEnv)); dir != "" {
			return dir
		}
	}
	return DefaultInstallDir()
}

// DefaultInstallDir is the installers' default target: $HOME/.local/bin.
func DefaultInstallDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "bin")
}

func latestVersion(ctx context.Context, o Options) (string, error) {
	if o.VersionURLEnv != "" {
		if url := strings.TrimSpace(os.Getenv(o.VersionURLEnv)); url != "" {
			version, err := pointerVersion(ctx, url)
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", o.VersionURLEnv, err)
			}
			return version, nil
		}
	}

	// Prefer the env-k.dev pointer, as the installers do. A missing or stale
	// pointer must not block upgrades, so any failure falls through to the
	// release list.
	if o.VersionURL != "" {
		if version, err := pointerVersion(ctx, o.VersionURL); err == nil {
			return version, nil
		}
	}

	api := fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=100", Repo)
	body, err := get(ctx, api)
	if err != nil {
		return "", fmt.Errorf("checking releases: %w", err)
	}
	var releases []struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &releases); err != nil {
		return "", fmt.Errorf("parsing release list: %w", err)
	}
	tags := make([]string, 0, len(releases))
	for _, release := range releases {
		tags = append(tags, release.TagName)
	}
	version := newestVersion(tags, o.TagPrefix)
	if version == "" {
		return "", fmt.Errorf("no %s* release found", o.TagPrefix)
	}
	return version, nil
}

// pointerVersion reads a plain-text version file and validates it.
func pointerVersion(ctx context.Context, url string) (string, error) {
	body, err := get(ctx, url)
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(body))
	if !validVersion(version) {
		return "", fmt.Errorf("%s returned an invalid version %q", url, version)
	}
	return version, nil
}

// newestVersion returns the highest version among tags with the given prefix.
// It does not trust the release list's order: GitHub has returned newer
// releases after older ones, which made "first match" report a stale latest
// (e.g. cli-v2.9.9 when cli-v2.9.11 existed).
func newestVersion(tags []string, prefix string) string {
	newest := ""
	for _, tag := range tags {
		if !strings.HasPrefix(tag, prefix) {
			continue
		}
		version := strings.TrimPrefix(tag, prefix)
		if !validVersion(version) {
			continue
		}
		if newest == "" || IsNewer(newest, version) {
			newest = version
		}
	}
	return newest
}

func validVersion(version string) bool {
	if version == "" {
		return false
	}
	for _, r := range version {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') || r == '.' || r == '+' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// IsNewer reports whether latest is newer than current. Unversioned/dev
// builds are treated as older so a release can replace them.
func IsNewer(current, latest string) bool {
	current = strings.TrimSpace(current)
	latest = strings.TrimSpace(latest)
	if current == "" || current == "UNVERSIONED" || current == "dev" {
		return true
	}
	cv, cok := parseVersion(current)
	lv, lok := parseVersion(latest)
	if !cok || !lok {
		return current != latest
	}
	for i := 0; i < len(cv) || i < len(lv); i++ {
		var c, l int
		if i < len(cv) {
			c = cv[i]
		}
		if i < len(lv) {
			l = lv[i]
		}
		if l > c {
			return true
		}
		if l < c {
			return false
		}
	}
	return false
}

func parseVersion(version string) ([]int, bool) {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if i := strings.IndexAny(version, "-+"); i >= 0 {
		version = version[:i]
	}
	parts := strings.Split(version, ".")
	if len(parts) == 0 {
		return nil, false
	}
	out := make([]int, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

func runInstaller(ctx context.Context, url string, env []string, in io.Reader, out, errOut io.Writer) error {
	body, err := get(ctx, url)
	if err != nil {
		return fmt.Errorf("downloading installer: %w", err)
	}
	tmp, err := os.CreateTemp("", "envk-install-*.sh")
	if err != nil {
		return fmt.Errorf("creating installer temp file: %w", err)
	}
	path := tmp.Name()
	defer os.Remove(path)
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return fmt.Errorf("writing installer: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing installer: %w", err)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Errorf("making installer executable: %w", err)
	}

	bash, err := exec.LookPath("bash")
	if err != nil {
		return fmt.Errorf("bash is required to run the installer; install bash or run the installer manually from %s", url)
	}

	cmd := exec.CommandContext(ctx, bash, path)
	cmd.Env = env
	cmd.Stdin = in
	cmd.Stdout = out
	cmd.Stderr = errOut
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("installer failed: %w", err)
	}
	return nil
}

func appendFilteredEnv(env []string, key, value string) []string {
	if key == "" {
		return env
	}
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}

func get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		io.Copy(io.Discard, res.Body)
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	var body bytes.Buffer
	if _, err := io.Copy(&body, io.LimitReader(res.Body, 10<<20)); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

// InstallerDir returns the directory the running executable lives in
// (symlinks resolved): the legacy directory an upgrade cleans up when it
// installs somewhere else.
func InstallerDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe)
}

// cleanupLegacyInstall removes the installed binary and alias left in
// legacyDir when the upgrade installed into a different targetDir. It never
// removes the newly installed file (os.SameFile guards directory aliases and
// Windows path spellings) and only removes an alias symlink that points back
// into legacyDir. Best-effort: failures come back as notes for the user.
func cleanupLegacyInstall(legacyDir, targetDir, binary, alias string) (removed, notes []string) {
	if legacyDir == "" || targetDir == "" || binary == "" {
		return nil, nil
	}
	if sameDir(legacyDir, targetDir) {
		return nil, nil
	}
	names := []string{binary}
	if alias != "" && alias != binary {
		names = append(names, alias)
	}
	if runtime.GOOS == "windows" {
		for i, n := range names {
			if !strings.HasSuffix(strings.ToLower(n), ".exe") {
				names[i] = n + ".exe"
			}
		}
	}
	for _, name := range names {
		oldPath := filepath.Join(legacyDir, name)
		info, err := os.Lstat(oldPath)
		if err != nil || info.IsDir() {
			continue
		}
		// Never touch the file the installer just wrote (the same directory
		// can be spelled differently, e.g. under Git Bash on Windows).
		if newPath := filepath.Join(targetDir, name); sameFileAs(newPath, oldPath) {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			// An alias symlink is ours only when it points back into the
			// legacy directory (envkey -> envk). Anything else is left alone.
			if link, err := os.Readlink(oldPath); err == nil {
				linkPath := link
				if !filepath.IsAbs(linkPath) {
					linkPath = filepath.Join(legacyDir, linkPath)
				}
				if !sameDir(filepath.Dir(linkPath), legacyDir) {
					continue
				}
			}
		}
		if err := os.Remove(oldPath); err != nil {
			notes = append(notes, fmt.Sprintf("could not remove the legacy install at %s: %v (remove it manually)", oldPath, err))
			continue
		}
		removed = append(removed, oldPath)
	}
	return removed, notes
}

func sameFileAs(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// sameDir compares two directories after resolving relative paths and
// symlinks; Windows comparisons are case-insensitive.
func sameDir(a, b string) bool {
	canon := func(p string) string {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		return filepath.Clean(p)
	}
	a, b = canon(a), canon(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
