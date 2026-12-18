package sessionrelay

import (
	"context"
	"time"
)

// Codex threads and Pi sessions have no Claude hook to put them on the
// Sessions page, so the relay announces them itself, with the same
// hook-shaped events the hook sends (POST /api/v1/agent-events).

// announceEvery: an unchanged session is announced again this often, so
// the Sessions page keeps it live; a change is announced at once.
const announceEvery = time.Minute

// openSession is one session the relay serves for another CLI.
type openSession struct {
	ID     string // hub session id, with its CLI prefix
	Active bool   // the agent is working (a turn runs)
	Cwd    string
	Remote string
	Branch string
	Name   string // shown on the Sessions page, e.g. "Codex · fix tests"
}

// announcer remembers what it last told the hub, so an idle machine does
// not post an event per session every poll.
type announcer struct {
	seen map[string]announced
}

type announced struct {
	active bool
	at     time.Time
}

// announce posts new, changed and stale sessions and ends the ones that
// are gone since the last call. A failed post is tried again next poll.
func (a *announcer) announce(ctx context.Context, hub *Hub, open []openSession, now time.Time) {
	if a.seen == nil {
		a.seen = map[string]announced{}
	}
	live := make(map[string]bool, len(open))
	for _, s := range open {
		live[s.ID] = true
		was, ok := a.seen[s.ID]
		if ok && was.active == s.Active && now.Sub(was.at) < announceEvery {
			continue
		}
		event := "Stop" // idle: waiting for the person
		if s.Active {
			event = "UserPromptSubmit"
		}
		if hub.Event(ctx, sessionEvent(s, event)) == nil {
			a.seen[s.ID] = announced{active: s.Active, at: now}
		}
	}
	for sid := range a.seen {
		if live[sid] {
			continue
		}
		if hub.Event(ctx, map[string]any{"session_id": sid, "hook_event_name": "SessionEnd"}) == nil {
			delete(a.seen, sid)
		}
	}
}

// sessionEvent is the hook-shaped event the hub stores for a session.
func sessionEvent(s openSession, event string) map[string]any {
	return map[string]any{
		"session_id":      s.ID,
		"hook_event_name": event,
		"cwd":             s.Cwd,
		"_iamhero": map[string]string{
			"git_remote":   s.Remote,
			"git_branch":   s.Branch,
			"session_name": s.Name,
		},
	}
}
