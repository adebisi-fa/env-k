// Package auth holds the server's authentication primitives: the IP allowlist,
// the auth-token key/scheme, and the community license. authenticate() itself
// (the auth-context loader) builds on these.
package auth

import "net/netip"

// IPMatchesAny mirrors core's ipMatchesAny: checkIp matches if it equals any
// plain IP in ipList or falls inside any CIDR. Invalid inputs never match
// (deny), matching the safe default.
func IPMatchesAny(checkIP string, ipList []string) bool {
	addr, err := netip.ParseAddr(checkIP)
	if err != nil {
		return false
	}
	for _, entry := range ipList {
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			if prefix.Contains(addr) {
				return true
			}
			continue
		}
		if other, err := netip.ParseAddr(entry); err == nil && other == addr {
			return true
		}
	}
	return false
}
