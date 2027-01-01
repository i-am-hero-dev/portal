// Package owneremail is the one way the owner e-mail list
// (FEEDBACK_ADMIN_EMAILS) is normalised and matched. The admin page, the
// feedback developer tools, the signup notice and the rate-level migration all
// decide "is this the owner" from that list; each used to lower-case it on its
// own.
//
// The "Bearer token is never an owner session" rule of the admin page is a
// different rule about the request, not the e-mail, and stays in its gate.
package owneremail

import (
	"slices"
	"strings"
)

// Normalize returns the list trimmed and lower-cased with blanks dropped.
func Normalize(list []string) []string {
	out := make([]string, 0, len(list))
	for _, e := range list {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			out = append(out, e)
		}
	}
	return out
}

// Is reports whether email is in the owner list, ignoring case and
// surrounding spaces on both sides. An empty email is never an owner.
func Is(owners []string, email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	return email != "" && slices.Contains(Normalize(owners), email)
}
