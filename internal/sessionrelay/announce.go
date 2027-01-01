package sessionrelay

import (
	"context"
	"errors"
	"net/http"
	"slices"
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

	Problem string // why the open session takes no messages; "" = it does
}

// announcer remembers what it last told the hub, so an idle machine does
// not post an event per session every poll.
type announcer struct {
	seen map[string]announced
}

type announced struct {
	active  bool
	problem string
	at      time.Time
}

// announce posts new, changed and stale sessions. A failed post is tried
// again next poll.
func (a *announcer) announce(ctx context.Context, hub *Hub, open []openSession, now time.Time) {
	if a.seen == nil {
		a.seen = map[string]announced{}
	}
	for _, s := range open {
		was, ok := a.seen[s.ID]
		if ok && was.active == s.Active && was.problem == s.Problem && now.Sub(was.at) < announceEvery {
			continue
		}
		event := "Stop" // idle: waiting for the person
		if s.Active {
			event = "UserPromptSubmit"
		}
		if hub.Event(ctx, sessionEvent(s, event)) == nil {
			a.seen[s.ID] = announced{active: s.Active, problem: s.Problem, at: now}
		}
	}
}

// expect takes a session that the runner before this one announced, so that its
// end is told too.
func (a *announcer) expect(sid string) {
	if a.seen == nil {
		a.seen = map[string]announced{}
	}
	a.seen[sid] = announced{}
}

// end tells the hub that these sessions are closed. It stays announced when the
// hub did not take it, so the caller can tell it again at the next poll, unless
// the hub refused it for good.
//
// closedAt has the sessions that are proved to be closed: the hub frees their
// claims from before that time. One that is not in it may be open and only not
// served any more. looked is a time from before the caller looked. All are times
// of the hub, see Hub.Now.
func (a *announcer) end(ctx context.Context, hub *Hub, sids []string, closedAt map[string]time.Time, looked time.Time) {
	for _, sid := range sids {
		ev := map[string]any{"session_id": sid, "hook_event_name": "SessionEnd"}
		if at, proved := closedAt[sid]; proved {
			ev["closed_at"], ev["checked_at"] = at.Format(time.RFC3339Nano), looked.Format(time.RFC3339Nano)
		}
		taken, err := hub.End(ctx, ev)
		if taken || endRefused(err) {
			delete(a.seen, sid)
			continue
		}
		// The hub may have taken it and only its answer was lost: a session that
		// is back is told at once.
		a.seen[sid] = announced{}
	}
}

// missing are the announced sessions that are not in open.
func (a *announcer) missing(open []openSession) (sids []string) {
	for sid := range a.seen {
		if !slices.ContainsFunc(open, func(s openSession) bool { return s.ID == sid }) {
			sids = append(sids, sid)
		}
	}
	return sids
}

// endRefused: the hub itself refused this end and would again (not valid, or a
// session of somebody else). Any other error, also a 403 or 404 that a proxy may
// give for a moment, is worth another try.
func endRefused(err error) bool {
	var st *statusError
	return errors.As(err, &st) &&
		(st.Code == http.StatusBadRequest || st.Code == http.StatusConflict || st.Code == http.StatusUnprocessableEntity)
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

			"delivery_problem": s.Problem,
		},
	}
}
