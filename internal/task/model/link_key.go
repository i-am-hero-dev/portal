// Package model — link_key.go computes the comparison key of a link. Two
// tasks "share" a link when their keys are equal, so "tasks from this
// meeting / repo" can be found with one indexed equality lookup.
package model

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"iamhero.dev/pkg/errx"
)

// LinkKey returns the normalised identity of a link URL, or "" when raw is
// not a valid link URL (see ParseLinkURL). Rules:
//   - https/http: scheme and host lower-cased, default port dropped, trailing
//     slash of the path dropped, fragment dropped, utm_* parameters dropped,
//     remaining parameters sorted. The path stays case-sensitive (GitHub and
//     most servers treat it so).
//   - obsidian://: the identity is the vault and the file= parameter (lower
//     case, ".md" dropped). Obsidian links to one note differ in parameter
//     order, encoding and the .md suffix, and open the same note.
//
// The function is idempotent: LinkKey(LinkKey(u)) == LinkKey(u), so a key
// taken from a page can be passed back in.
func LinkKey(raw string) string {
	_, u, err := ParseLinkURL(raw)
	if err != nil {
		return ""
	}
	if u.Scheme == "vault" {
		return "vault:" + u.Opaque // the vault path is the identity, case kept
	}
	if strings.EqualFold(u.Scheme, "obsidian") {
		if k := obsidianKey(u); k != "" {
			return k
		}
	}
	return webKey(u)
}

// obsidianKey keys an obsidian://open?vault=V&file=F link; "" when it has no
// file parameter (such a link falls back to the generic key).
func obsidianKey(u *url.URL) string {
	q := u.Query()
	file := strings.ToLower(strings.TrimSpace(q.Get("file")))
	file = strings.TrimSuffix(file, ".md")
	if file == "" {
		return ""
	}
	out := url.Values{}
	out.Set("file", file)
	if v := strings.ToLower(strings.TrimSpace(q.Get("vault"))); v != "" {
		out.Set("vault", v)
	}
	return "obsidian://open?" + out.Encode()
}

// webKey keys any other URL: scheme, host, path and the non-tracking query.
func webKey(u *url.URL) string {
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if (scheme == "https" && strings.HasSuffix(host, ":443")) || (scheme == "http" && strings.HasSuffix(host, ":80")) {
		host = host[:strings.LastIndex(host, ":")]
	}
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(strings.ToLower(k), "utm_") {
			q.Del(k)
		}
	}
	key := scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/")
	if len(q) > 0 {
		// Values.Encode sorts the parameters by name.
		key += "?" + q.Encode()
	}
	return key
}

// MaxLinkKeyLen bounds a key taken from a query parameter or tool input.
const MaxLinkKeyLen = MaxLinkURLLen

// ValidateLinkKey checks a key that arrives from outside (the ?link= page
// parameter): non-empty, bounded, no control characters, and a scheme we
// store. Anything else would only ever match nothing, so it is a form error.
func ValidateLinkKey(key string) error {
	if key == "" || utf8.RuneCountInString(key) > MaxLinkKeyLen {
		return errx.Validation("link filter must be a link key of at most 2000 characters")
	}
	if LinkKey(key) == "" {
		return errx.Validation("link filter must be an https, http, obsidian or vault link key")
	}
	return nil
}
