package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/envkey/envkey/public/app/client/cli/internal/state"
)

// The two local UI support routes replace desktop-shell IPC for a
// browser-hosted UI (docs/core-process-api.md "Local UI support routes").
// They authenticate through the same middleware as /state and /action in both
// modes; /alive stays the only open route in token mode.

const maxUILogBody = 4 << 20 // 4 MiB per batch; the UI batches console lines

type uiLogEntry struct {
	Msg any   `json:"msg"`
	Obj []any `json:"obj,omitempty"`
}

// handleUILog is POST /log: append an authenticated UI log batch to the
// desktop log file (the core daemon log by default).
func (s *Server) handleUILog(w http.ResponseWriter, r *http.Request) {
	var batch []uiLogEntry
	if err := decodeJSONBody(w, r, &batch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad request. Expected a JSON array of log entries."})
		return
	}
	if s.cfg.LogFilePath == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "No desktop log file is configured."})
		return
	}
	if err := appendUILog(s.cfg.LogFilePath, batch, time.Now()); err != nil {
		s.cfg.Logf("core process /log: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Could not write the desktop log file."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func appendUILog(path string, batch []uiLogEntry, now time.Time) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	ts := now.UTC().Format(time.RFC3339Nano)
	for _, entry := range batch {
		msg := uiLogMessage(entry.Msg)
		line := ts + " [ui-console] " + msg
		if len(entry.Obj) > 0 {
			if data, err := json.Marshal(entry.Obj); err == nil {
				line += " " + string(data)
			}
		}
		if _, err := fmt.Fprintln(f, line); err != nil {
			return err
		}
	}
	return nil
}

func uiLogMessage(msg any) string {
	if s, ok := msg.(string); ok {
		return s
	}
	if msg == nil {
		return "undefined"
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return fmt.Sprint(msg)
	}
	return string(raw)
}

// errorReportRequest is the POST /report-error body.
type errorReportRequest struct {
	Message string `json:"message"`
	UserID  string `json:"userId"`
	Email   string `json:"email"`
}

// handleReportError is POST /report-error: run the installed CLI's
// error-report command with the supplied message (bridge.rs::report_error).
func (s *Server) handleReportError(w http.ResponseWriter, r *http.Request) {
	var req errorReportRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad request. Expected {\"message\": ...}."})
		return
	}
	if strings.TrimSpace(req.Message) == "" && req.UserID == "" && req.Email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Bad request. A message is required."})
		return
	}
	if err := s.cfg.RunErrorReport(req.Message, req.UserID, req.Email); err != nil {
		s.cfg.Logf("core process /report-error: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Could not start the error report."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	defer r.Body.Close()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUILogBody))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

// errorReportArgs mirrors bridge.rs::report_error_args: empty flags are
// omitted (JS truthiness).
func errorReportArgs(message, user, email string) []string {
	args := []string{"core", "report-error"}
	for _, flag := range []struct{ name, value string }{
		{"--message", message},
		{"--user", user},
		{"--email", email},
	} {
		if flag.value != "" {
			args = append(args, flag.name, flag.value)
		}
	}
	return args
}

// installedCLIPath mirrors bridge.rs::installed_cli_path plus the Go
// installer's ~/.local/bin default (formerly ~/bin), with the running
// executable as the last resort (the core process is itself the installed CLI).
func installedCLIPath() (string, error) {
	exe := "envkey"
	if runtime.GOOS == "windows" {
		exe = "envkey.exe"
	}
	candidates := []string{"/usr/local/bin/" + exe}
	if home, err := state.HomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", exe),
			filepath.Join(home, "bin", exe))
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	if self, err := os.Executable(); err == nil {
		return self, nil
	}
	return "", fmt.Errorf("couldn't find the installed envkey CLI")
}

// runInstalledErrorReport spawns `envkey core report-error ...` detached with
// discarded stdio, like the TS execErrorReport fire-and-forget.
func runInstalledErrorReport(message, user, email string) error {
	bin, err := installedCLIPath()
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, errorReportArgs(message, user, email)...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
