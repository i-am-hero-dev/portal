package vault

import (
	"net"
	"net/url"
	"strings"

	"iamhero.dev/pkg/errx"
)

// checkBaseURL validates the public URL a proxy reports and returns it
// without a trailing slash. Links are redirected there, so it must be a
// plain https host name: no user info, no query or fragment, no IP literal
// and no local name (a link must never point a browser at its own network).
func checkBaseURL(raw string) (string, error) {
	bad := errx.Validation("base_url must be the proxy's public https:// URL with a host name, e.g. https://files.example.com")
	if raw == "" || len(raw) > 300 {
		return "", bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", bad
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || net.ParseIP(host) != nil || !strings.Contains(host, ".") ||
		host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", bad
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/"), nil
}
