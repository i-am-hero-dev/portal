package model

import (
	"regexp"
	"strings"
	"time"
)

// Why says why a session is a member of a room.
type Why string

const (
	// WhyHeldTask: the session holds (or, within the window, held) a task of
	// the project, or the task of a task room.
	WhyHeldTask Why = "held task"
	// WhyWorkedInRepo: the session worked in a repo or folder that the
	// project's routing rules cover.
	WhyWorkedInRepo Why = "worked in repo"
	// WhyJoined: the session called join_room.
	WhyJoined Why = "joined"
)

// MembershipWindow is how far back activity counts: a session that held a
// task of the project or worked in its repo in the last 24 hours is a member.
const MembershipWindow = 24 * time.Hour

// Member is an open session that listens to a room.
type Member struct {
	Session string
	Name    string
	Machine string
	// Why lists every reason, in a fixed order.
	Why []Why
	// Holds is true when the session holds the room's task right now (an open
	// claim interval); a request in a task room goes to these.
	Holds bool
}

// Hit is one activity of a session in a room, as the activity source
// reports it. Room is set only when a source answers "which rooms is this
// session active in".
type Hit struct {
	Session string
	Room    string
	Why     Why
	Holds   bool
}

// Membership is a stored join or leave of a session in a room. A leave
// removes the session from the room even if its activity would keep it
// there; a later join puts it back.
type Membership struct {
	TenantID string    `bson:"tenantID"`
	Room     string    `bson:"room"`
	Session  string    `bson:"session"`
	Joined   bool      `bson:"joined"`
	At       time.Time `bson:"at"`
}

// SessionInfo is the part of a session the room needs.
type SessionInfo struct {
	ID      string
	Name    string
	Machine string
	// Open is false once the session has ended (SessionEnd).
	Open bool
}

// mentionRe finds "@<session id prefix>": at least 8 characters of a
// session id (hex digits and dashes), not glued to a preceding word
// character, so an e-mail address or "a@deadbeef" is not a mention.
var mentionRe = regexp.MustCompile(`(?:^|[^0-9A-Za-z_@])@([0-9A-Fa-f][0-9A-Fa-f-]{7,63})`)

// Mentions returns the lower-case id prefixes mentioned in a line, without
// repeats, in order of appearance.
func Mentions(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range mentionRe.FindAllStringSubmatch(text, -1) {
		p := strings.ToLower(strings.TrimRight(m[1], "-"))
		if len(p) >= 8 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
