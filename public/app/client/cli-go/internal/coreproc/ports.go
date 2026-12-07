package coreproc

import (
	"os"
	"strconv"
)

// Default ports from docs/core-process-api.md. Clients hardcode these; the
// desktop shell probes 19049 then 19047.
const (
	DefaultMainPort   = 19047
	DefaultWSPort     = 19048
	DefaultStatusPort = 19049
)

// Ports is the loopback listener set of one core process.
type Ports struct {
	Main   int
	WS     int
	Status int
}

// DefaultPorts returns the protocol defaults, overridable per listener via
// ENVK_CORE_PROC_MAIN_PORT / ENVK_CORE_PROC_WS_PORT /
// ENVK_CORE_PROC_STATUS_PORT. The override exists for sandboxed tests so a
// developer's real daemon on 19047 is never touched.
func DefaultPorts() Ports {
	return Ports{
		Main:   envPort("ENVK_CORE_PROC_MAIN_PORT", DefaultMainPort),
		WS:     envPort("ENVK_CORE_PROC_WS_PORT", DefaultWSPort),
		Status: envPort("ENVK_CORE_PROC_STATUS_PORT", DefaultStatusPort),
	}
}

// MainURL is the HTTP base URL clients use (localhost, matching the TS core
// library; the listeners themselves bind 127.0.0.1 only).
func (p Ports) MainURL() string {
	return "http://localhost:" + strconv.Itoa(p.Main)
}

func envPort(name string, fallback int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 0 || port > 65535 {
		return fallback
	}
	return port
}
