// Package safehttp provides an HTTP client for calling user-supplied URLs
// (reminder and event webhooks) without exposing the internal network:
// https only, no private/loopback/link-local targets (checked again at dial
// time against DNS rebinding), no redirects.
package safehttp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"iamhero.dev/pkg/outcall"
)

// errPrivateAddress is returned when a URL (webhook, @prod scenario) resolves to a non-public IP.
var errPrivateAddress = errors.New("the URL resolves to a private or local address")

// ValidateWebhookURL checks the static rules: https only, a host name or
// public IP, no credentials in the URL, no local host name. DNS is re-checked
// at dial time. It is the one URL rule of the product: webhooks, @prod checks
// and the runner's MCP hosts all go through it (ResolvesPublic* add the
// lookup).
func ValidateWebhookURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("webhook URL must be https://host/… without credentials")
	}
	host := u.Hostname()
	if isLocalName(host) {
		return errPrivateAddress
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicIP(ip) {
		return errPrivateAddress
	}
	return nil
}

// localSuffixes are host name endings that never name a public host:
// localhost, mDNS (.local) and the internal zone (a cloud metadata host such
// as metadata.google.internal lives there).
var localSuffixes = []string{".localhost", ".local", ".internal"}

// isLocalName reports whether a host name is local by its spelling. A trailing
// dot (the absolute form "localhost.") names the same host.
func isLocalName(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if h == "localhost" {
		return true
	}
	for _, suf := range localSuffixes {
		if strings.HasSuffix(h, suf) {
			return true
		}
	}
	return false
}

// deniedNets are ranges that net.IP's helpers do not classify as private but
// that still reach internal infrastructure: CGNAT/Tailscale (100.100.100.200
// metadata), "this network", IETF protocol assignments, benchmarking,
// reserved, and the NAT64 / 6to4 prefixes that embed an arbitrary IPv4.
var deniedNets = mustCIDRs(
	"100.64.0.0/10", "0.0.0.0/8", "192.0.0.0/24", "198.18.0.0/15",
	"240.0.0.0/4", "64:ff9b::/96", "2002::/16",
)

func mustCIDRs(list ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(list))
	for _, c := range list {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic("safehttp: bad CIDR " + c) // programmer error, caught by any test
		}
		out = append(out, n)
	}
	return out
}

// isPublicIP rejects loopback, private, link-local, multicast, unspecified
// and the deniedNets ranges — the targets of SSRF (cloud metadata, local
// services, Mongo). IPv4-mapped IPv6 (::ffff:10.0.0.1) is unwrapped by
// net.IP.To4, so the IPv4 rules apply to it as well.
func isPublicIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	blocked := ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified()
	if blocked {
		return false
	}
	for _, n := range deniedNets {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

// NewSafeHTTPClient returns a client whose dialer checks the resolved IP of
// every connection (so DNS rebinding cannot reach a private address) and
// which does not follow redirects.
func NewClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("parse dial address: %w", err)
			}
			if ip := net.ParseIP(host); ip == nil || !isPublicIP(ip) {
				return errPrivateAddress
			}
			return nil
		},
	}
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: 5 * time.Second,
		MaxIdleConns:        10,
		IdleConnTimeout:     30 * time.Second,
	}
	return &http.Client{
		Timeout: timeout,
		// Every outbound call of the app that goes to an address a user
		// supplied (webhooks, reminders, push, prod checks) is logged, host only.
		Transport: &outcall.Transport{Base: transport, Target: "webhook", HostOnly: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Lookup resolves a host name to addresses; net.DefaultResolver's
// LookupIPAddr has this shape, and tests replace it (no DNS in unit tests).
type Lookup func(ctx context.Context, host string) ([]net.IPAddr, error)

// ResolvesPublic checks raw like ValidateWebhookURL and also resolves its
// host now: a name pointing at a private or local address is refused when
// the URL is saved, not only when it is called (@prod scenarios).
func ResolvesPublic(ctx context.Context, raw string) error {
	return ResolvesPublicWith(ctx, raw, net.DefaultResolver.LookupIPAddr)
}

// ResolvesPublicWith is ResolvesPublic with the resolver given by the caller.
// An IP literal in the URL is checked as it is, without a lookup.
func ResolvesPublicWith(ctx context.Context, raw string, lookup Lookup) error {
	if err := ValidateWebhookURL(raw); err != nil {
		return err
	}
	u, _ := url.Parse(strings.TrimSpace(raw)) //nolint:errcheck // parsed above
	if net.ParseIP(u.Hostname()) != nil {
		return nil // an IP literal was judged by ValidateWebhookURL
	}
	ips, err := lookup(ctx, u.Hostname())
	if err != nil {
		return fmt.Errorf("resolve %s: %w", u.Hostname(), err)
	}
	for _, ip := range ips {
		if !isPublicIP(ip.IP) {
			return errPrivateAddress
		}
	}
	return nil
}
