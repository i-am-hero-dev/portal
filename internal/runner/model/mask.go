package model

import (
	"regexp"
	"strings"
)

var emailRe = regexp.MustCompile(`[^\s@<>"']+@[^\s@<>"']+\.[^\s@<>"']+`)

// MaskEmail hides an address but for its first character and its domain:
// "alice@example.com" becomes "a***@example.com". Masking a masked address
// changes nothing, so it can be applied at both ends.
func MaskEmail(addr string) string {
	local, domain, ok := strings.Cut(addr, "@")
	if !ok {
		return addr
	}
	first := []rune(local)
	if len(first) == 0 {
		return "***@" + domain
	}
	return string(first[0]) + "***@" + domain
}

// MaskEmails masks every address found inside text.
func MaskEmails(text string) string {
	return emailRe.ReplaceAllStringFunc(text, MaskEmail)
}
