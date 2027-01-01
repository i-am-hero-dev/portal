// Package sessionpick finds the Claude Code session a scheduled message
// should go to at fire time.
//
// A reminder stores a selector (session id, name, folder, machine), not just
// an id, because Claude Code gives a restarted session a new id while the
// work, folder and name stay the same. The message is meant for "that
// session", whichever id it has now.
package sessionpick

import (
	"time"

	eventmodel "iamhero.dev/internal/agentevent/model"
)

// Selector is what a reminder remembers about its target session.
type Selector struct {
	SessionID string
	// Name is the session's display name (title, else Claude Code's name).
	Name    string
	Cwd     string
	Machine string
}

// Steps tried by Pick, in order, and the names reported in the attempt log.
const (
	StepID   = "id"
	StepName = "name"
	StepCwd  = "cwd+machine"
)

// Result is the outcome of one Pick: the chosen session (nil when none
// matched), how it was found, and what was tried, for the run status.
type Result struct {
	Session *eventmodel.Session
	// Step is the step that matched ("" when nothing did).
	Step string
	// Tried lists the steps that had something to match on.
	Tried []string
}

// Pick chooses among sessions, which must already be limited to the
// reminder's tenant. Only sessions with a live channel qualify: the channel
// is the only way a message reaches a session. Order: the same id, else the
// same display name, else the same folder on the same machine. Several
// matches in one step resolve to the one whose channel was seen last. Sessions
// whose channel is late are tried only when no other session matches at all.
func Pick(sessions []eventmodel.Session, sel Selector, now time.Time) Result {
	var res Result
	steps := []struct {
		name  string
		valid bool
		match func(*eventmodel.Session) bool
	}{
		{StepID, sel.SessionID != "", func(s *eventmodel.Session) bool { return s.SessionID == sel.SessionID }},
		{StepName, sel.Name != "", func(s *eventmodel.Session) bool { return s.DisplayName() == sel.Name }},
		{StepCwd, sel.Cwd != "" && sel.Machine != "", func(s *eventmodel.Session) bool {
			return s.Cwd == sel.Cwd && s.Machine == sel.Machine
		}},
	}
	for _, live := range []func(*eventmodel.Session, time.Time) bool{
		(*eventmodel.Session).PolledLately, (*eventmodel.Session).HasLiveChannel,
	} {
		res.Tried = nil
		for _, step := range steps {
			if !step.valid {
				continue
			}
			res.Tried = append(res.Tried, step.name)
			best := lastSeen(sessions, func(s *eventmodel.Session) bool { return live(s, now) && step.match(s) })
			if best != nil {
				res.Session, res.Step = best, step.name
				return res
			}
		}
	}
	return res
}

// lastSeen is the matching session whose channel polled last, or nil.
func lastSeen(sessions []eventmodel.Session, match func(*eventmodel.Session) bool) *eventmodel.Session {
	var best *eventmodel.Session
	for i := range sessions {
		s := &sessions[i]
		if match(s) && (best == nil || s.ChannelSeenAt.After(*best.ChannelSeenAt)) {
			best = s
		}
	}
	return best
}
