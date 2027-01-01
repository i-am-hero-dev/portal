package views

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/agentevent/model"
)

// stuckCount is how many rows are estimated to be stuck (shown as a chip on
// phones, where the subtitle is hidden).
func stuckCount(v *AllSessionsView) int {
	n := 0
	for i := range v.Rows {
		if v.Rows[i].Estimate == model.EstimateStuck {
			n++
		}
	}
	return n
}

// liveNote is the Live panel's subtitle: how many sessions carry each
// estimate, in the order of the panel. Every number is an estimate.
func liveNote(v *AllSessionsView) string {
	counts := map[model.Estimate]int{}
	live := v.Live()
	for i := range live {
		counts[live[i].Estimate]++
	}
	hosted := v.liveCount() - len(live)
	if len(live)+hosted == 0 {
		return "· nothing running"
	}
	var parts []string
	for _, e := range []model.Estimate{model.EstimateStuck, model.EstimateWaiting, model.EstimateActive, model.EstimateIdle, model.EstimateOffline} {
		if n := counts[e]; n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+e.Short())
		}
	}
	if hosted > 0 {
		parts = append(parts, strconv.Itoa(hosted)+" hosted")
	}
	return "· " + strings.Join(parts, " · ") + " · estimates"
}

// minutes renders a duration as whole minutes ("22 min"), at least 1.
func minutes(d time.Duration) string {
	return itoa(max(1, int(d.Minutes()))) + " min"
}

// sessionLabel is what the owner sees as the session's name: its title or
// name, else the short id.
func sessionLabel(r *AllSessionRow) string {
	if n := r.DisplayName(); n != "" {
		return n
	}
	return shortSession(r.SessionID)
}

// estimateChip maps the watchdog's estimate to a chip class: red = probably
// stuck, amber = waits for the owner, green = events arrive, outline = quiet.
func estimateChip(e model.Estimate) string {
	switch e {
	case model.EstimateStuck:
		return "t-chip t-s-red"
	case model.EstimateWaiting:
		return "t-chip t-s-amber"
	case model.EstimateActive:
		return "t-chip t-s-green"
	}
	return "t-chip t-s-out"
}

// estimateTitle says what the estimate rests on, for the chip's hover text.
func estimateTitle(r *AllSessionRow) string {
	switch r.Estimate {
	case model.EstimateStuck:
		return "Estimated from hook events only: it holds a task, its turn is open and nothing arrived for " + itoa(int(r.StuckAfter.Minutes())) + " min. It may still be thinking or running a long step."
	case model.EstimateWaiting:
		return "Estimated from hook events only: its last event was a question or a notification for you."
	case model.EstimateOffline:
		return "Estimated: the session ended (SessionEnd), or its machine looks gone: the runner there has not called in for 10 minutes and the session has been silent as long."
	case model.EstimateIdle:
		return "Estimated from hook events only: no task is held, or its turn ended."
	}
	return "Estimated from hook events only: events keep arriving."
}

// nudgeURL and releaseURL are the form targets of a stuck row's actions;
// the session id is agent-written, so the segment is path-escaped.
func nudgeURL(sessionID string) string {
	return "/sessions/" + url.PathEscape(sessionID) + "/stuck/nudge"
}

func releaseURL(sessionID string) string {
	return "/sessions/" + url.PathEscape(sessionID) + "/stuck/release"
}

// sessionOnTaskURL is the session's own entry on its task's page: the task
// page lists each session that worked the task as a row with its turns, and
// on load a #sess- fragment opens the Sessions tab and that row (task-sheet.js).
// Without a task id it falls back to the task itself.
func sessionOnTaskURL(r *AllSessionRow) string {
	if r.TaskID == nil {
		return "/t/" + r.TaskKey
	}
	return "/t/" + r.TaskKey + "#sess-" + r.TaskID.Hex() + "-" + url.PathEscape(r.SessionID)
}

// whyID is the id of the line that explains a stuck row, which the action
// group points at; built from the whole session id so two sessions with the
// same first characters do not share it.
func whyID(sessionID string) string { return "stuck-why-" + url.PathEscape(sessionID) }
