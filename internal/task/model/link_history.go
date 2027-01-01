// Package model — link_history.go logs link additions and removals on a task,
// so the Activity tab shows who attached or detached what (like TagChange).
package model

import (
	"net/url"
	"time"
)

// MaxLinkHistory bounds the link change log kept on a task (newest kept).
const MaxLinkHistory = 50

// LinkChange is one entry of a task's link log, shown in the Activity tab.
// Label is untrusted text (an agent may write the title); views escape it.
type LinkChange struct {
	// Label is the link title, or the URL host when the link has no title.
	Label string `bson:"label"             json:"label"`
	// Removed: the link was taken off; otherwise it was added.
	Removed bool `bson:"removed,omitempty" json:"removed,omitempty"`
	// Source marks an entry about the task source (set/cleared), not a link;
	// it shares the log so both land in the Activity tab in one atomic write.
	Source bool `bson:"source,omitempty" json:"source,omitempty"`
	// By is the actor's display name (agent token name or "you").
	By string `bson:"by"                json:"by"`
	// ByID is the person who did it, empty for an agent, the system and older entries; it only
	// names them to other readers.
	ByID string    `bson:"byID,omitempty"    json:"byID,omitempty"`
	At   time.Time `bson:"at"                json:"at"`
}

// LinkLabel names a link in the log: its title, else the host of its URL,
// else the raw URL (a URL without a host cannot pass validation, but stored
// data may predate it).
func LinkLabel(l Link) string {
	if l.Title != "" {
		return l.Title
	}
	if u, err := url.Parse(l.URL); err == nil && u.Host != "" {
		return u.Host
	}
	return l.URL
}

// DiffLinks compares two link lists by URL and returns one entry per link
// that was removed (present in old only) and per link that was added
// (present in next only). Edits of a title or note on the same URL are not
// logged: the link itself stayed. Removals come first so a replace reads
// "removed A, added B".
func DiffLinks(old, next []Link, by string, at time.Time) []LinkChange {
	inOld := make(map[string]bool, len(old))
	for _, l := range old {
		inOld[l.URL] = true
	}
	inNext := make(map[string]bool, len(next))
	for _, l := range next {
		inNext[l.URL] = true
	}
	var out []LinkChange
	for _, l := range old {
		if !inNext[l.URL] {
			out = append(out, LinkChange{Label: LinkLabel(l), Removed: true, By: by, At: at})
		}
	}
	for _, l := range next {
		if !inOld[l.URL] {
			out = append(out, LinkChange{Label: LinkLabel(l), By: by, At: at})
		}
	}
	return out
}
