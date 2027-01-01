package actor

import (
	"regexp"
	"slices"
	"strings"
)

// markedSession is an actor id whose session names the claude process with a
// mark of when it started: "<token>#<host>-<pid>-<mark>".
var markedSession = regexp.MustCompile(`^(.+#[0-9]+-[0-9]+)-[0-9]+$`)

// HolderIDs returns the ids under which the actor may hold a claim: its own,
// and for a session with a start mark also the name without it. An older
// plugin sent no mark, so a claim taken before the plugin updated in a running
// session is held under that name.
//
// Only in this direction: a claim taken with a mark is never of a caller
// without one, nor of a caller with another mark (another process).
func HolderIDs(id string) []string {
	if m := markedSession.FindStringSubmatch(id); m != nil {
		return []string{id, m[1]}
	}
	return []string{id}
}

// Holds reports whether what is held under heldBy is the actor's with this id.
func Holds(id, heldBy string) bool { return slices.Contains(HolderIDs(id), heldBy) }

// processName is a session name that a claude process sends with every call,
// with or without the start mark.
var processName = regexp.MustCompile(`^[0-9]+-[0-9]+(-[0-9]+)?$`)

// MayHold is Holds, and also true for an actor that names no session when a
// session of its token holds the claim under its session id. Such a client
// (Codex, Pi) gives the id with claim_task only, so its other calls cannot be
// told from the holder's. A claim held under the name of a claude process was
// taken by a client that names itself in its calls, so a call without a name is
// not its holder's.
//
// Use it to ask "is this the holder's own doing", never to let a claim be
// taken over.
func MayHold(id, heldBy string) bool {
	if Holds(id, heldBy) {
		return true
	}
	token, session, named := strings.Cut(heldBy, "#")
	return named && token == id && !processName.MatchString(session)
}
