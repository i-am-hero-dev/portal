package views

import (
	"net/url"
	"path"
	"strconv"
	"time"

	"iamhero.dev/internal/agentevent/model"
)

// NoChannelHint is shown for a session that cannot receive messages: the
// channel is the only way a message reaches a session.
const NoChannelHint = "No iamhero channel: this session cannot receive messages until it is restarted with the channel."

// AllSessionsView is the data of the tenant-wide /sessions page.
type AllSessionsView struct {
	Rows []AllSessionRow
	// Now is the render time; "3 min ago" is computed against it.
	Now time.Time
	// Dispatch shows the dispatcher box (an Anthropic key is configured).
	Dispatch bool
}

// DispatchView is the dispatcher box with the last answer.
type DispatchView struct {
	// Instruction is kept in the field after an error, cleared on success.
	Instruction string
	Reply       string
	Sent        []DispatchSent
}

// DispatchSent is one message the dispatcher queued.
type DispatchSent struct {
	SessionID string
	Machine   string
	TaskKey   string
	Text      string
}

// AllSessionRow is one session with the direct messages sent to it.
type AllSessionRow struct {
	model.SessionRow
	// Messages are the newest direct messages, newest first (only loaded for
	// sessions that are not idle, to keep the page to a few queries).
	Messages []SentMessage
}

// SentMessage is one direct message as the page shows it.
type SentMessage struct {
	Text      string
	By        string
	CreatedAt time.Time
	// Delivered is when a channel handed it to the session; nil = waiting.
	Delivered *time.Time
	Via       string
	// Seen is when the session's hook found the message in the transcript
	// (the model received it). The runner only writes into the session,
	// which queues the message there, so "sent" and "read" differ.
	Seen *time.Time
	// Uncertain is set when the runner's write broke off: it may or may not
	// have arrived, and it is not sent again by itself.
	Uncertain *time.Time
	// Reply marks the session's own answer (reply_to_owner): By is the
	// agent, and there is no delivery state to show.
	Reply bool
}

// SeenTimeout is how long a message the runner wrote into a session may
// stay unread before the page says so. A busy session reads it at the end
// of its turn; after this the owner should look, since nothing resends it.
const SeenTimeout = 10 * time.Minute

// SeenTimeoutText is SeenTimeout in words for the page ("10 minutes").
func SeenTimeoutText() string {
	return strconv.Itoa(int(SeenTimeout.Minutes())) + " minutes"
}

// Unread reports a runner-written message that the model has not received
// within SeenTimeout. A late read turns it into "read" again, because the
// page checks Seen first.
func (m SentMessage) Unread(now time.Time) bool {
	return m.Seen == nil && m.Uncertain == nil && m.Delivered != nil && m.Via == "runner" &&
		now.Sub(*m.Delivered) > SeenTimeout
}

// stateChip maps a liveness state to its status chip class: green = an agent
// works now, amber = it waits for the person, grey outline = gone quiet.
func stateChip(s model.LivenessState) string {
	switch s {
	case model.LivenessActive:
		return "t-chip t-s-green"
	case model.LivenessPaused:
		return "t-chip t-s-amber"
	}
	return "t-chip t-s-out"
}

// ago renders a duration since t in the shortest readable unit.
func ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return itoa(int(d.Minutes())) + " min ago"
	case d < 48*time.Hour:
		return itoa(int(d.Hours())) + " h ago"
	}
	return itoa(int(d.Hours()/24)) + " d ago"
}

// dirName is the last folder of the session's working directory: enough to
// tell repos apart in a row; the full path is in the title.
func dirName(cwd string) string {
	if cwd == "" {
		return ""
	}
	return path.Base(cwd)
}

// formID is the id of the row's message field (labels and tests use it).
func formID(sessionID string) string { return "smsg-" + shortSession(sessionID) }

func itoa(n int) string { return strconv.Itoa(n) }

// titleURL is the rename form target of a row (path-escaped like sendURL).
func titleURL(sessionID string) string {
	return "/sessions/" + url.PathEscape(sessionID) + "/title"
}

// sendURL is the form target of a row. Session ids come from the hook
// payload (agent-written), so the segment is path-escaped.
func sendURL(sessionID string) string {
	return "/sessions/" + url.PathEscape(sessionID) + "/messages"
}

// Live is the active sessions, then the paused ones, newest first within
// each: the ones worth looking at.
func (v AllSessionsView) Live() []AllSessionRow {
	var out []AllSessionRow
	for _, st := range []model.LivenessState{model.LivenessActive, model.LivenessPaused} {
		for i := range v.Rows {
			r := &v.Rows[i]
			if r.State == st {
				out = append(out, *r)
			}
		}
	}
	return out
}

// Idle is every session that is neither active nor paused, in list order.
func (v AllSessionsView) Idle() []AllSessionRow {
	var out []AllSessionRow
	for i := range v.Rows {
		r := &v.Rows[i]
		if r.State != model.LivenessActive && r.State != model.LivenessPaused {
			out = append(out, *r)
		}
	}
	return out
}

// liveNote is the Live panel's subtitle: how many of each, or that nothing
// is running.
func liveNote(v AllSessionsView) string {
	active, paused := 0, 0
	for i := range v.Rows {
		r := &v.Rows[i]
		switch r.State {
		case model.LivenessActive:
			active++
		case model.LivenessPaused:
			paused++
		}
	}
	if active+paused == 0 {
		return "· nothing running"
	}
	return "· " + strconv.Itoa(active) + " active · " + strconv.Itoa(paused) + " paused"
}
