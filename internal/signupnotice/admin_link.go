package signupnotice

import (
	"net/url"
	"regexp"
	"strings"
)

// hexID is a user id: the 24 hex characters of a Mongo object id.
var hexID = regexp.MustCompile(`^[0-9a-f]{24}$`)

// adminUserURL is the address of a user's page on /admin, built from the hub
// address and the user's id. It returns "" (no link in the mail) unless the
// base is an http(s) address and the id is a plain id: the link is the one
// thing in the mail that is not shown as text, so it is checked at render time.
func adminUserURL(base, userID string) string {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || !hexID.MatchString(userID) {
		return ""
	}
	return u.String() + "/admin/users/" + userID
}
