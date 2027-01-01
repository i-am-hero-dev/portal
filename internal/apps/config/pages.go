package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// PagesConfig is the separate site that serves agent-written task pages
// (iamhero.page). Empty BaseURL = the feature is off: no upload tool, no
// panel, no host routing. The page host must differ from the hub host, or the
// agent's HTML would run on the hub's own origin.
type PagesConfig struct {
	BaseURL string `env:"PAGES_BASE_URL"`
	// PublicBaseURL is a second site of its own that serves the public pages
	// (/p/<slug>), so a public page that gets its domain blocked cannot take
	// the task pages down with it. Empty = public pages stay on BaseURL.
	PublicBaseURL string `env:"PUBLIC_PAGES_BASE_URL"`
	// AbuseContact is the e-mail address printed in the strip of every public
	// page for abuse reports. Empty hides the line.
	AbuseContact string `env:"PAGES_ABUSE_CONTACT"`
}

// abuseContactRe is a plain address: it ends up in a mailto: link on a page
// that strangers see, so nothing else (spaces, query parts, several addresses)
// may pass.
var abuseContactRe = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,24}$`)

// Enabled reports whether task pages are configured.
func (c PagesConfig) Enabled() bool { return c.BaseURL != "" }

// Host is the host name (without port) requests for pages arrive on.
func (c PagesConfig) Host() string {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// PublicOrigin is the origin public page addresses are built on: the public
// site when one is set, else the task pages site.
func (c PagesConfig) PublicOrigin() string {
	if c.PublicBaseURL != "" {
		return c.PublicBaseURL
	}
	return c.BaseURL
}

// PublicHost is the host name (without port) the public site answers on, ""
// when public pages share the task pages site.
func (c PagesConfig) PublicHost() string {
	u, err := url.Parse(c.PublicBaseURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// validatePublic checks PUBLIC_PAGES_BASE_URL: the same origin rules as
// PAGES_BASE_URL, and a registrable domain of its own, neither the hub's, the
// task pages' nor a sub or parent domain of either (cookies and the block
// list of one must never reach the other).
func (c PagesConfig) validatePublic(app AppConfig) error {
	if c.PublicBaseURL == "" {
		return nil
	}
	if c.BaseURL == "" {
		return fmt.Errorf("PUBLIC_PAGES_BASE_URL needs PAGES_BASE_URL: the pages feature is off without it")
	}
	u, err := url.Parse(c.PublicBaseURL)
	if err != nil || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || strings.HasSuffix(c.PublicBaseURL, "/") {
		return fmt.Errorf("PUBLIC_PAGES_BASE_URL must be an origin like https://example.link without a trailing slash, got %q", c.PublicBaseURL)
	}
	if u.Scheme != "https" && (!app.IsDevOrTest() || u.Scheme != "http") {
		return fmt.Errorf("PUBLIC_PAGES_BASE_URL must use https outside development, got %q", c.PublicBaseURL)
	}
	// Only a bare origin: user info would put another host into every address
	// built from the raw value, a fragment or an explicit port has no place.
	if u.User != nil || u.Fragment != "" || (!app.IsDevOrTest() && u.Port() != "") {
		return fmt.Errorf("PUBLIC_PAGES_BASE_URL must be a plain origin (no user info, port or fragment), got %q", c.PublicBaseURL)
	}
	own := strings.ToLower(u.Hostname())
	others := []string{c.Host()}
	if hub, err := url.Parse(app.BaseURL); err == nil {
		others = append(others, strings.ToLower(hub.Hostname()))
	}
	for _, o := range others {
		if o == "" {
			continue
		}
		if own == o {
			return fmt.Errorf("PUBLIC_PAGES_BASE_URL must be a different host than the hub and PAGES_BASE_URL")
		}
		if !app.IsDevOrTest() && (strings.HasSuffix(own, "."+o) || strings.HasSuffix(o, "."+own)) {
			return fmt.Errorf("PUBLIC_PAGES_BASE_URL must not be a subdomain of %s (or the other way round): it needs its own registrable domain", o)
		}
	}
	return nil
}

// validate: https in production (http only for local development), no path,
// and never the hub's own host.
func (c PagesConfig) validate(app AppConfig) error {
	if c.AbuseContact != "" && !abuseContactRe.MatchString(c.AbuseContact) {
		return fmt.Errorf("PAGES_ABUSE_CONTACT must be one e-mail address, got %q", c.AbuseContact)
	}
	if c.BaseURL == "" {
		return c.validatePublic(app)
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return fmt.Errorf("PAGES_BASE_URL must be an origin like https://iamhero.page, got %q", c.BaseURL)
	}
	if strings.HasSuffix(c.BaseURL, "/") {
		return fmt.Errorf("PAGES_BASE_URL must not have a trailing slash, got %q", c.BaseURL)
	}
	if u.Scheme != "https" && (!app.IsDevOrTest() || u.Scheme != "http") {
		return fmt.Errorf("PAGES_BASE_URL must use https outside development, got %q", c.BaseURL)
	}
	// A bad APP_BASE_URL has its own check; without a hub host there is
	// nothing to compare with.
	hub, err := url.Parse(app.BaseURL)
	if err != nil {
		return c.validatePublic(app) //nolint:nilerr // the bad hub URL is reported by the APP_BASE_URL check
	}
	hubHost, pagesHost := strings.ToLower(hub.Hostname()), strings.ToLower(u.Hostname())
	if hubHost == pagesHost {
		return fmt.Errorf("PAGES_BASE_URL must be a different host than APP_BASE_URL: pages are untrusted HTML")
	}
	// A sibling or child of the hub's domain could share cookies with it; the
	// pages must live on their own registrable domain. Local development
	// (pages.localhost next to localhost) is the one exception.
	if !app.IsDevOrTest() && (strings.HasSuffix(pagesHost, "."+hubHost) || strings.HasSuffix(hubHost, "."+pagesHost)) {
		return fmt.Errorf("PAGES_BASE_URL must not be a subdomain of the hub's host (or the other way round): cookies could be shared")
	}
	return c.validatePublic(app)
}
