package views

import (
	"net/url"
	"path"
	"slices"
	"strconv"
	"time"

	"iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// NoChannelHint is shown for a session that never had a channel: it is the
// only way a message reaches a session.
const NoChannelHint = "No iamhero channel: this session cannot receive messages until it is restarted with the channel."

// cannotReceive says why the session gets no messages: the runner's reason
// for an open session it cannot reach, its end, a silent or a missing channel.
func cannotReceive(r *AllSessionRow, now time.Time) string {
	if why := r.Undeliverable(now); why != "" {
		return "This session is open but cannot take messages: " + why + "."
	}
	if r.Closed {
		return "This session has ended: it cannot receive messages."
	}
	if r.DeliveryProblem != "" {
		return "This session cannot receive messages now. The last problem was: " + r.DeliveryProblem + "."
	}
	if r.ChannelSeenAt != nil {
		return "This session cannot receive messages now: its channel has been silent since " +
			r.ChannelSeenAt.UTC().Format("2006-01-02 15:04 UTC") + ". The session may be open or closed. Sending works again if the channel comes back."
	}
	return NoChannelHint
}

// noChannelChip is the chip of a session that gets no messages.
func noChannelChip(r *AllSessionRow, now time.Time) string {
	if r.Undeliverable(now) != "" {
		return "not reachable"
	}
	return "no channel"
}

// AllSessionsView is the data of the tenant-wide /sessions page.
type AllSessionsView struct {
	Rows []AllSessionRow
	// Runs are the agents that a runner hosts.
	Runs []*runnermodel.Run
	// Project is the key the page is narrowed to, "" for all.
	Project string
	// Open is the session or run whose details the address asks for.
	Open string
	// Now is the render time; "3 min ago" is computed against it.
	Now time.Time
	// Dispatch shows the dispatcher box (an Anthropic key is configured).
	Dispatch bool
	// Notice is the one-line result of the action that produced this render
	// ("Nudge sent ...", "Released ..."); empty on a plain load or refresh.
	Notice string
	// Weeks are the weekly counts of runner-hosted sessions, newest first.
	Weeks []runnermodel.WeekCount
	// Folders is the "add this folder to a project" form.
	Folders *FolderForm
}

// DispatchView is the dispatcher box with the last answer.
type DispatchView struct {
	// Instruction is kept in the field after an error, cleared on success.
	Instruction string
	JobID       string
	Failed      bool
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

// AllSessionRow is one session. Its messages are read only when it is opened.
type AllSessionRow struct {
	model.BoardRow
	// Messages are the newest direct messages, newest first.
	Messages []SentMessage
}

// DetailView is an opened session. View carries what its forms need; its Rows
// are empty.
type DetailView struct {
	Row  AllSessionRow
	Log  []model.Activity
	View AllSessionsView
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

// domID is the id of a part of a session's row. It holds the whole session id:
// a refresh puts drafts and focus back by it, and the short form of two Codex
// sessions ("codex-01") is often the same, so one got the other's draft.
func domID(part, sessionID string) string { return part + "-" + url.PathEscape(sessionID) }

// formID is the id of the row's message field (labels and tests use it).
func formID(sessionID string) string { return domID("smsg", sessionID) }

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

// liveRank orders the Live panel by what the chips say: probably stuck
// first, then waiting for the owner, then active, then the rest.
func liveRank(r *AllSessionRow) int {
	switch r.Estimate {
	case model.EstimateStuck:
		return 0
	case model.EstimateWaiting:
		return 1
	case model.EstimateActive:
		return 2
	}
	return 3
}

// isLive reports whether a row belongs in the Live panel: a session that works
// or waits (by its age), or one the watchdog flags however old its last event.
func isLive(r *AllSessionRow) bool {
	if r.Estimate == model.EstimateOffline {
		return false // ended, or its machine looks gone: nothing to act on
	}
	if r.Estimate == model.EstimateStuck || r.Estimate == model.EstimateWaiting {
		return true
	}
	return r.State == model.LivenessActive || r.State == model.LivenessPaused
}

// Live is the sessions worth looking at: probably stuck first, then waiting
// for the owner, then the rest in list order (newest first).
func (v *AllSessionsView) Live() []AllSessionRow {
	var out []AllSessionRow
	for i := range v.Rows {
		if r := &v.Rows[i]; isLive(r) {
			out = append(out, *r)
		}
	}
	// Stable, so within a rank active stays before paused and newest first.
	slices.SortStableFunc(out, func(a, b AllSessionRow) int { return liveRank(&a) - liveRank(&b) })
	return out
}

// Idle is every session that is not in the Live panel, in list order.
func (v *AllSessionsView) Idle() []AllSessionRow {
	var out []AllSessionRow
	for i := range v.Rows {
		if r := &v.Rows[i]; !isLive(r) {
			out = append(out, *r)
		}
	}
	return out
}
