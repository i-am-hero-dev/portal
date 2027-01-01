// Package gitsha is the one check for a full git commit sha. The delivery
// deploy endpoint, the auto-merge activity and the GitHub event/API clients
// each kept their own 40-hex pattern; a sha that is put in a URL, a git
// argument or a stored key must pass this first.
package gitsha

import "regexp"

// fullRe is a full SHA-1 commit id in lower case, as git and GitHub print it.
var fullRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Full reports whether s is exactly 40 lower-case hex characters. Short shas
// and upper case are refused: callers compare shas as strings, so one
// spelling per commit keeps those comparisons honest.
func Full(s string) bool { return fullRe.MatchString(s) }
