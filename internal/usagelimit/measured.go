package usagelimit

import (
	"encoding/json"
	"time"
)

// Measured is what the program of a session last reported of the limits of the
// login that it uses itself. The zero value: nothing is known to be used up.
type Measured struct {
	// Refused: requests are refused because the plan is used up.
	Refused bool `json:"refused,omitempty"`
	// ResetAt is when they pass again; zero = it was not said.
	ResetAt time.Time `json:"resetAt,omitzero"`
}

// usedUp is false after the reset: the report is then of an earlier window.
func (m Measured) usedUp(now time.Time) bool {
	return m.Refused && (m.ResetAt.IsZero() || m.ResetAt.After(now) && m.ResetAt.Sub(now) <= MaxWait)
}

// FromClaude reads a rate_limit_event line of Claude Code, false for any other
// line. Claude sends one whenever the state of its login changes. The state of a
// single window is not read: a full one alone does not mean that requests are refused.
func FromClaude(raw []byte) (Measured, bool) {
	var l struct {
		Type string `json:"type"`
		Info struct {
			Status   string `json:"status"`
			ResetsAt int64  `json:"resetsAt"` // unix seconds
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(raw, &l) != nil || l.Type != "rate_limit_event" || l.Info.Status == "" {
		return Measured{}, false
	}
	if l.Info.Status != "rejected" {
		return Measured{}, true
	}
	m := Measured{Refused: true}
	if l.Info.ResetsAt > 0 {
		m.ResetAt = time.Unix(l.Info.ResetsAt, 0).UTC()
	}
	return m, true
}

// Confirm completes the stop with what was measured: the time of the reset when the
// message named none. False = the message alone could be an ordinary refusal and the
// plan is not known to be used up: the turn failed, and nothing is waited for.
func (s *Stop) Confirm(m Measured, now time.Time) bool {
	if !m.usedUp(now) {
		return !s.Unsure
	}
	if s.ResetAt.IsZero() {
		s.ResetAt = m.ResetAt
	}
	return true
}
