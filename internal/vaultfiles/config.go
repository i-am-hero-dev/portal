// Package vaultfiles is files-proxy (HERO-118): it runs on the machine that
// holds one vault and serves one file per hub-signed link. Nothing else — no
// listing, no upload, no admin UI. It calls the hub (enroll, heartbeat, usage
// report); the hub never calls it.
//
// A link is spent once (/f/<token>) and turned into a viewing session in the
// URL (/v/<session>/<name>) that covers the many Range requests of a video
// player. The session lives in the URL, not a cookie, because Safari hands
// video to AVFoundation, which drops the browser's cookies.
package vaultfiles

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"
)

// Defaults.
const (
	beatEvery  = time.Minute
	sessionTTL = 2 * time.Hour
)

// Config is files-proxy's settings (flags or env, see cmd/files-proxy).
type Config struct {
	Root      string // vault directory served (read only)
	Listen    string // listen address, e.g. 127.0.0.1:8099 behind Caddy
	PublicURL string // https URL people reach, reported to the hub
	HubURL    string // https://iamhero.dev
	StateFile string // enrollment state (token, keys, session key), mode 0600
	// PushGrants, when set, turns on the push receiver (/push/*): paired
	// source machines may mirror a folder into the vault. It is the file the
	// grants are kept in. Empty: the proxy stays strictly read only.
	PushGrants string
	// TrustedProxies: X-Forwarded-For is believed only from these networks
	// (the local Caddy). Empty: the TCP peer is the client.
	TrustedProxies []*net.IPNet
}

// Validate checks the settings needed to serve.
func (c *Config) Validate() error {
	var errs []error
	if st, err := os.Stat(c.Root); err != nil || !st.IsDir() {
		errs = append(errs, fmt.Errorf("root %q is not a readable directory", c.Root))
	}
	if c.Listen == "" {
		errs = append(errs, errors.New("listen address is required"))
	}
	if u, err := url.Parse(c.PublicURL); err != nil || u.Scheme != "https" || u.Host == "" {
		errs = append(errs, errors.New("public URL must be https://host"))
	}
	if err := checkHubURL(c.HubURL); err != nil {
		errs = append(errs, err)
	}
	if c.StateFile == "" {
		errs = append(errs, errors.New("state file is required"))
	}
	return errors.Join(errs...)
}

// checkHubURL: the hub must be https, except a localhost hub for dev.
func checkHubURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return errors.New("hub URL is required, e.g. https://iamhero.dev")
	}
	if u.Scheme != "https" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		return errors.New("hub URL must be https:// (http only for localhost)")
	}
	return nil
}

// ParseCIDRs reads "10.0.0.0/8,127.0.0.1/32"; a bare IP means that one host.
func ParseCIDRs(s string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if ip := net.ParseIP(part); ip != nil && ip.To4() != nil {
				part += "/32"
			} else {
				part += "/128"
			}
		}
		_, n, err := net.ParseCIDR(part)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %w", part, err)
		}
		out = append(out, n)
	}
	return out, nil
}
