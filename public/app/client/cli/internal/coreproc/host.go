package coreproc

import (
	"errors"
	"strings"
)

// NormalizeHost validates and normalizes a stored API host. Accounts persist
// the bare "host[:port]" form: every request origin is built as
// "https://" + hostUrl, matching the TypeScript client store. The https://
// scheme may be given for convenience and is stripped; any other scheme,
// path, query, fragment, userinfo or whitespace is rejected so a typo can
// never silently point the core at an unexpected origin.
func NormalizeHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "", errors.New("host is required")
	}
	if strings.HasPrefix(host, "https://") {
		host = strings.TrimPrefix(host, "https://")
	} else if strings.Contains(host, "://") {
		return "", errors.New("host must use https; remove the scheme or use https://")
	}
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		return "", errors.New("host must be host[:port] only: no path, query or fragment")
	}
	if strings.Contains(host, "@") {
		return "", errors.New("host must not contain credentials")
	}
	if strings.ContainsAny(host, " \t\r\n") {
		return "", errors.New("host must not contain whitespace")
	}
	if strings.HasPrefix(host, ":") || strings.HasSuffix(host, ":") {
		return "", errors.New("host has an empty hostname or port")
	}
	return host, nil
}
