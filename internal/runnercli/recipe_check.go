package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// allowedSettings are the claude settings a recipe may give the agent
// (HERO-169 review). Anything that runs a program (hooks, apiKeyHelper,
// statusLine), changes the environment (env: proxies, base URLs, PATH),
// turns on MCP servers or grants permissions is refused.
var allowedSettings = map[string]bool{
	"model":                 true,
	"alwaysThinkingEnabled": true,
	"includeCoAuthoredBy":   true,
	"permissions":           true, // only its deny and ask lists, see below
}

func allowedSetting(k string, v any) error {
	if !allowedSettings[k] {
		return fmt.Errorf("setting %q is not allowed in a run (allowed: model, alwaysThinkingEnabled, includeCoAuthoredBy, permissions.deny/ask)", k)
	}
	if k == "permissions" {
		m, ok := v.(map[string]any)
		if !ok {
			return errors.New("permissions must be a map with deny and/or ask")
		}
		for pk := range m {
			if pk != "deny" && pk != "ask" {
				return fmt.Errorf("permissions.%s is not allowed in a run: only deny and ask can narrow what the agent does", pk)
			}
		}
	}
	return nil
}

// checkMCPURL accepts an https URL of a public host only: no credentials,
// no localhost, no private, loopback, link-local (cloud metadata) or
// container-network address, also not by what the name resolves to now
// (HERO-169 review: the host joins the VM's allow-list).
func checkMCPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("needs an https URL without credentials")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("%s is a local name", host)
	}
	ips := []net.IP{net.ParseIP(host)}
	if ips[0] == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		addrs, lerr := lookupIP(ctx, host)
		if lerr != nil {
			return fmt.Errorf("%s does not resolve: %w", host, lerr)
		}
		ips = ips[:0]
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || isCGNAT(ip) {
			return fmt.Errorf("%s is not a public address (%s)", host, ip)
		}
	}
	return nil
}

// lookupIP resolves names; tests replace it (no DNS in unit tests).
var lookupIP = net.DefaultResolver.LookupIPAddr

// isCGNAT: 100.64.0.0/10 (carrier NAT, Tailscale) is not public either.
func isCGNAT(ip net.IP) bool {
	v4 := ip.To4()
	return v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64
}
