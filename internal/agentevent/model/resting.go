package model

import "time"

// RestingSince is when the session ended its turn and did nothing since, nil while it is in
// one. EndedAt does not tell: an idle Codex or Pi session reports its end again every minute.
func (s *Session) RestingSince() *time.Time {
	if s.EndedAt == nil || s.RestsSince == nil { // the second: from before it was stored
		return s.EndedAt
	}
	return s.RestsSince
}
