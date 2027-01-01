package model

import "strings"

// ByCodex: the session id or the name of its client says so.
func ByCodex(id, name string) bool {
	return strings.Contains(id, "#codex-") || strings.Contains(strings.ToLower(name), "codex")
}

// WorkedByCodex reports whether a Codex session ever claimed the task or handed
// it over. Its own model must not judge such work. A Codex session shows in the
// name of its client or in its session id, whichever it gave.
func WorkedByCodex(t *Task, comments []*Comment) bool {
	if c := t.Claim; c != nil && ByCodex(c.ActorID, c.ActorName) {
		return true
	}
	for i := range t.ClaimStarts {
		if ByCodex(t.ClaimStarts[i].ByID, "") {
			return true
		}
	}
	for i := range t.ClaimLog {
		if e := &t.ClaimLog[i]; e.Action != ClaimActionReleased && ByCodex(e.ByID, e.ByName) {
			return true
		}
	}
	for i := range t.StatusHistory {
		if c := &t.StatusHistory[i]; c.To == StatusReview && ByCodex(c.ChangedBy, c.ActorName) {
			return true
		}
	}
	for _, c := range comments {
		if c.Report != nil && c.Report.State == ReportReadyForReview && ByCodex(handedOverBy(c), c.AuthorName) {
			return true
		}
	}
	return false
}
