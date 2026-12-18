package page

import (
	"path"
	"strings"
	"unicode/utf8"
)

// check validates the shape of an upload. It deliberately does not look
// inside the HTML: sanitising untrusted HTML is a losing game, the sandbox on
// the pages host is the defence (see the package comment).
func check(name string, data []byte) error {
	if len(data) == 0 {
		return ErrEmpty
	}
	if len(data) > MaxSize {
		return ErrTooBig
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	if ext != ".html" && ext != ".htm" {
		return ErrType
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return ErrType
	}
	return nil
}

// cleanTitle trims the title and cuts it to MaxTitle characters. Control
// characters are dropped; the title is escaped by templ wherever it is shown.
func cleanTitle(title, fallback string) string {
	title = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(title))
	if title == "" {
		title = fallback
	}
	if r := []rune(title); len(r) > MaxTitle {
		title = string(r[:MaxTitle])
	}
	return title
}
