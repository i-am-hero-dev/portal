package model

import (
	"slices"
	"strings"

	"iamhero.dev/pkg/errx"
)

// Where a commit of the default branch is.
const (
	WhereProduction = "production" // it is the commit that runs
	WhereReleased   = "released"   // GitHub lists it among the commits production is built on
	WhereWaiting    = "waiting"    // it came after production
	WhereUnknown    = "unknown"    // none of these is proved
)

// Where says where a commit that the branch once had is. That the branch had it
// before production does not make it live: a force push may have taken it off.
func (l *Line) Where(sha string) string {
	switch {
	case sha == l.Production:
		return WhereProduction
	case l.ShippedIn == l.Production && slices.Contains(l.Shipped, sha):
		return WhereReleased
	case l.Base == l.Production && l.Find(sha) >= 0:
		return WhereWaiting
	}
	return WhereUnknown
}

// Resolve returns the full sha of a commit the line knows: production, one
// after it, or an earlier head of the branch.
func (l *Line) Resolve(sha string) (string, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if len(sha) < 7 {
		return "", errx.Validation("sha: give at least 7 digits of the commit")
	}
	found := ""
	for _, known := range slices.Concat([]string{l.Production}, l.SHAs(), l.Shipped, l.Heads) {
		if !strings.HasPrefix(known, sha) || known == found {
			continue
		}
		if found != "" {
			return "", errx.Validation("sha: more than one commit begins with " + sha + ", give more digits")
		}
		found = known
	}
	if found == "" {
		return "", errx.NotFound("iamhero did not see " + sha + " on the default branch of this project")
	}
	return found, nil
}
