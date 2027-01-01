// Package views renders the automatic reviews of a task.
package views

import (
	"strings"

	"iamhero.dev/internal/reaction"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/tasktier"
)

// RowView is the reviews row of one task.
type RowView struct {
	TaskID  string
	Records []reaction.Record // the newest first
}

// current are the reviews that count; the ones a newer commit replaced are
// only counted, their verdicts stay in the comments.
func (v *RowView) current() []reaction.Record {
	out := make([]reaction.Record, 0, len(v.Records))
	for i := range v.Records {
		if !v.Records[i].Stale {
			out = append(out, v.Records[i])
		}
	}
	return out
}

func (v *RowView) url() string { return "/tasks/" + v.TaskID + "/reactions" }

// triggers: a review changes with its run, and its end is also a comment.
func (v *RowView) triggers() string {
	return "fresh-refresh, run-changed-" + v.TaskID + " from:body, run-changed from:body, task-panel-comments-" + v.TaskID + " from:body, poll-offline-5m from:body"
}

func (v *RowView) helpID() string { return "reactions-help-" + v.TaskID }

// stateWord and stateChip are how a state reads and looks.
func stateWord(r *reaction.Record) string {
	switch r.State {
	case reaction.StateFailed, reaction.StateExpired:
		return "no reviewer"
	case reaction.StateRequested:
		if r.Last() != nil && r.Last().Problem == "" {
			if r.Review == tasktier.ReviewCodex {
				return "asked"
			}
			return "running"
		}
	}
	return r.State
}

func stateChip(r *reaction.Record) string {
	switch r.State {
	case reaction.StateOK:
		return "t-s-green"
	case reaction.StateBack:
		return "t-s-red"
	case reaction.StateFailed, reaction.StateExpired:
		return "t-s-amber"
	}
	return "t-s-out"
}

// codexDetail says which session has the review, or that one is looked for; ""
// when none was ever asked, which the reason says. Its id is cut like on the
// sessions page; get_task has all of it.
func codexDetail(r *reaction.Record, a *reaction.Attempt) string {
	switch {
	case r.State == reaction.StateRequested && (a == nil || a.Problem != ""):
		return "not sent to Codex yet"
	case a == nil:
		return ""
	}
	if _, hosted := runnermodel.CommitReviewerRun(a.Session); hosted {
		switch r.State {
		case reaction.StateOK, reaction.StateBack:
			return "by a hosted Codex session"
		case reaction.StateFailed, reaction.StateExpired:
			return "last tried a hosted Codex session"
		}
		return "sent to a hosted Codex session"
	}
	id := strings.TrimPrefix(a.Session, "codex-")
	id = id[:min(8, len(id))]
	if r.State == reaction.StateOK || r.State == reaction.StateBack {
		return "by session " + id
	}
	return "asked session " + id
}

// detail is the rest of the line after the state.
func detail(r *reaction.Record) string {
	parts := []string{r.ShortSHA()}
	switch a := r.Last(); {
	case r.Taken: // an attempt before it did not give this verdict
		parts = append(parts, "verdict of another review, see comments")
	case r.Review == tasktier.ReviewCodex:
		if d := codexDetail(r, a); d != "" {
			parts = append(parts, d)
		}
	case a != nil:
		by := "by "
		if r.State == reaction.StateFailed || r.State == reaction.StateExpired {
			by = "last tried "
		}
		parts = append(parts, by+a.Model)
	}
	switch {
	case r.State == reaction.StateOK:
	case r.Holds == tasktier.HoldsBoth:
		parts = append(parts, "merging and closing wait")
	case r.Holds == tasktier.HoldsMerge:
		parts = append(parts, "merging waits")
	case r.Holds == tasktier.HoldsClose:
		parts = append(parts, "closing waits")
	default:
		parts = append(parts, "nothing waits for it")
	}
	return strings.Join(parts, " · ")
}
