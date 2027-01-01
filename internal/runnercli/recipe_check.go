package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"iamhero.dev/pkg/safehttp"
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

// checkMCPURL accepts an https URL of a public host only: no credentials, no
// local name, no private, loopback, link-local (cloud metadata), CGNAT,
// reserved or embedded-IPv4 address, also not by what the name resolves to now
// (the host joins the VM's allow-list). The rule is the product's one URL
// check, pkg/safehttp; only the resolver is the runner's own, so tests can
// replace it.
func checkMCPURL(raw string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return safehttp.ResolvesPublicWith(ctx, raw, lookupIP)
}

// lookupIP resolves names; tests replace it (no DNS in unit tests).
var lookupIP = net.DefaultResolver.LookupIPAddr
