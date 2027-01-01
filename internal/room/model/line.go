// Package model holds the data of rooms: the lines said in them and the
// room names they are said in.
package model

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
)

// Kind says what a line is.
type Kind string

const (
	// KindSay is plain talk.
	KindSay Kind = "say"
	// KindRequest asks somebody in the room to do something.
	KindRequest Kind = "request"
	// KindSystem is written by iamhero itself (joins, claims); callers of the
	// MCP tools cannot post it.
	KindSystem Kind = "system"
)

// MaxText is the longest line text, in characters.
const MaxText = 2000

// Line is one entry of a room's log.
type Line struct {
	ID       bson.ObjectID `bson:"_id"      json:"id"`
	TenantID string        `bson:"tenantID" json:"-"`
	// Room is the normalized name without "#": "HERO" or "HERO-478".
	Room string `bson:"room" json:"room"`
	// ProjectKey is the project the room belongs to ("HERO" for both
	// examples above), so a project-wide view can read its task rooms too.
	ProjectKey string `bson:"projectKey" json:"project_key"`
	Kind       Kind   `bson:"kind"       json:"kind"`
	Text       string `bson:"text"       json:"text"`
	// Author is a display label: the session's name, else the token's name.
	Author string `bson:"author" json:"author"`
	// OwnerID is the person who said it or whose session did; "" = the
	// tenant's person. See HideFrom.
	OwnerID string `bson:"ownerID,omitempty" json:"-"`
	// AuthorSession is the session id when a session wrote it.
	AuthorSession string `bson:"authorSession,omitempty" json:"author_session,omitempty"`
	Machine       string `bson:"machine,omitempty"       json:"machine,omitempty"`
	// FromOwner marks a line the owner wrote (the web UI); it reaches every
	// member in full and counts as a request.
	FromOwner bool `bson:"fromOwner,omitempty" json:"from_owner,omitempty"`
	// Others is set by HideFrom, never stored: another member wrote the line.
	Others    bool      `bson:"-" json:"-"`
	CreatedAt time.Time `bson:"createdAt"               json:"created_at"`
	// DeliveredTo lists the sessions the full text of an owner line was
	// queued for, so a retry sends only to the ones that missed it.
	DeliveredTo []string `bson:"deliveredTo,omitempty" json:"-"`
}

// Who said a line, as a member reads it who did not.
const (
	OtherMember = "another member"
	OthersAgent = "another member's agent"
)

// WrittenBy reports whether the line is person's own or their agent's.
func (l *Line) WrittenBy(person string) bool {
	if l.OwnerID == "" {
		return person == l.TenantID
	}
	return person == l.OwnerID
}

// HideFrom drops what only the author's person may know when the reader is
// somebody else: which session and which machine the line came from.
func (l *Line) HideFrom(person string) {
	if l.WrittenBy(person) {
		return
	}
	l.AuthorSession, l.Machine = "", ""
	switch {
	case l.FromOwner:
		l.Others, l.Author = true, OtherMember // stored as "owner", which the reader would take for themselves
	case l.Kind != KindSystem:
		// The label is the session's name or its key's, which often names the machine.
		l.Author = OthersAgent
	}
}

// Ref is a parsed room name.
type Ref struct {
	// Name is the normalized room name without "#".
	Name string
	// ProjectKey is the project's key (the part before the dash).
	ProjectKey string
	// IsTask is true for a task room such as HERO-478.
	IsTask bool
}

// ParseRoom validates a room name ("#KEY" or "#KEY-123", the "#" optional,
// any case) and normalizes it (upper case, no "#"). The key shapes are
// pkg/taskkey's, checked before any name reaches the database or a log line.
func ParseRoom(name string) (Ref, error) {
	bad := errx.Validation("room must be #<PROJECT_KEY> or #<TASK_KEY>, e.g. #HERO or #HERO-478")
	n := strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(name), "#"))
	if taskkey.ValidProject(n) {
		return Ref{Name: n, ProjectKey: n}, nil
	}
	if !taskkey.Valid(n) {
		return Ref{}, bad
	}
	project, _, _ := strings.Cut(n, "-")
	return Ref{Name: n, ProjectKey: project, IsTask: true}, nil
}

// ParseKind checks the kind of a line an MCP caller posts. Empty means say;
// system is refused because only iamhero writes those.
func ParseKind(k string) (Kind, error) {
	switch Kind(strings.ToLower(strings.TrimSpace(k))) {
	case "", KindSay:
		return KindSay, nil
	case KindRequest:
		return KindRequest, nil
	}
	return "", errx.Validation("kind must be say or request")
}

// CleanText trims the text and checks its length.
func CleanText(text string) (string, error) {
	text = strings.TrimSpace(text)
	n := utf8.RuneCountInString(text)
	if n == 0 {
		return "", errx.Validation("text is required")
	}
	if n > MaxText {
		return "", errx.Validation(fmt.Sprintf("text is longer than %d characters", MaxText))
	}
	return text, nil
}

// Cursor is how far one session has read one room: the last line it was
// given. Rooms are read only through MCP, nothing is pushed into a session,
// so iamhero has to remember this for the session.
type Cursor struct {
	TenantID  string        `bson:"tenantID"`
	Session   string        `bson:"session"`
	Room      string        `bson:"room"`
	LineID    bson.ObjectID `bson:"lineID"`
	LineAt    time.Time     `bson:"lineAt"`
	UpdatedAt time.Time     `bson:"updatedAt"`
}

// Unread is how many lines of a room a session has not read.
type Unread struct {
	Room  string
	Count int64
	// LastAt is when the newest line of the room was said.
	LastAt time.Time
}
