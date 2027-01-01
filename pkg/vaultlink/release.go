package vaultlink

import "strings"

// ProxyRelease is the files-proxy release this code ships (HERO-125). Bump
// it when files-proxy changes in a way users should install: the hub flags
// machines reporting an older release on the Profile page. The proxy reports
// "<release>+<commit>" in its heartbeat.
const ProxyRelease = "0.4.0"

// ProxyVersion is what a proxy built from this code reports.
func ProxyVersion(commit string) string { return ProxyRelease + "+" + commit }

// Outdated reports whether a reported version is from another release than
// this hub's. Versions without a release part (built before 0.1.0) count as
// outdated.
func Outdated(reported string) bool {
	rel, _, _ := strings.Cut(reported, "+")
	return rel != ProxyRelease
}
