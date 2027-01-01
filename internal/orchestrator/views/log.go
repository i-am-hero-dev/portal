package views

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// LogCursor names the page of the run log in the address of the card, so that
// a refresh and a button of the card stay on it.
const LogCursor = "runs"

func (v *CardView) self() string { return v.at("") }

// at is the address of the card or of one of its actions, on this page of the log.
func (v *CardView) at(action string) string {
	if v.Before.IsZero() {
		return v.url() + action
	}
	return v.url() + action + "?" + LogCursor + "=" + v.Before.String()
}

func (v *CardView) olderURL() string {
	next := *v
	next.Before = orchestrator.AfterRun(&v.Log[len(v.Log)-1].Run)
	return next.self()
}

// length is 38s, 2m, 2m5s or 1h.
func length(d time.Duration) string {
	s := d.Round(time.Second).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// group is a run that did something, or neighbouring ones that did not.
type group []*orchestrator.LoggedRun

// quiet: it is over, went well and is known to have made no call that is in the log.
func quiet(r *orchestrator.LoggedRun) bool {
	return r.Log != nil && r.Log.Known() && r.Log.StepCount == 0 && !r.Live && r.Failed == ""
}

// folds: nobody waits to see what came of it. What the owner answered or wrote
// stays in sight, also when the run did nothing about it, and so does a run that passed over
// a task.
func folds(r *orchestrator.LoggedRun) bool {
	return quiet(r) && len(r.Log.Missed) == 0 && !slices.ContainsFunc(r.Log.Woke, func(w model.Reason) bool {
		return w.Kind == model.EventAnswer || w.Kind == model.EventCommand
	})
}

// foldID names the group i for the page. Newer runs join a group and the oldest
// ones leave the last one, so the run after it gives the name.
func foldID(all []group, i int) string {
	if i == len(all)-1 {
		return "last"
	}
	return all[i+1][0].RunID.Hex()
}

func groups(runs []orchestrator.LoggedRun) []group {
	var out []group
	for i := range runs {
		r := &runs[i]
		if n := len(out); n > 0 && folds(r) && folds(out[n-1][0]) {
			out[n-1] = append(out[n-1], r)
			continue
		}
		out = append(out, group{r})
	}
	return out
}

func (g group) oldest() *orchestrator.LoggedRun { return g[len(g)-1] }

// text is the line that stands for quiet runs.
func (g group) text() string {
	return strconv.Itoa(len(g)) + " runs changed nothing, " + clock(g.oldest().At) + " to " + clock(g[0].At)
}

// about: how long it took and what it cost, in one line.
func (v *CardView) about(r *orchestrator.LoggedRun) string {
	var parts []string
	switch {
	case v.waitsNow(r):
		parts = append(parts, "waits for a free place")
	case r.Live:
		parts = append(parts, "running")
	case !r.EndedAt.IsZero():
		parts = append(parts, length(r.EndedAt.Sub(r.At)))
	}
	switch {
	case r.Gone, r.USD == 0 && r.Floor:
		parts = append(parts, "cost not known")
	case r.USD > 0 && r.Floor:
		parts = append(parts, fmt.Sprintf("at least %.2f USD", r.USD))
	case r.USD > 0:
		parts = append(parts, fmt.Sprintf("%.2f USD", r.USD))
	}
	return strings.Join(append(parts, r.Models...), " · ")
}

// line is a step in words: what it did, the task as a link, the rest.
type line struct{ what, key, rest, note string }

var stepText = map[string]string{
	"assign_task": "assigned", "unassign_task": "took back", "start_run": "started a run on", "start_review": "started a review of",
	"end_review": "ended the review of", "update_task": "closed", "create_task": "created", "comment_task": "commented on",
	"ask_owner": "asked the owner on", "send_session_message": "wrote about", "hold_commit": "put a hold on",
	"clear_mark": "cleared a hold or an approval", "approve_commit": "approved for release", "wal_append": "wrote in the WAL",
}

func stepLine(s *model.Step) line {
	l := line{what: stepText[s.Tool], key: s.TaskKey, note: s.Note}
	if l.what == "" || s.Error != "" { // a call that was refused did nothing: its name
		l.what = strings.ReplaceAll(s.Tool, "_", " ")
	} else if s.Tool == "send_session_message" && l.key == "" {
		l.what = "wrote"
	}
	who := s.Who
	if len(who) == 36 && strings.Count(who, "-") == 4 { // a session without a name
		who = "session " + short(who)
	}
	switch {
	case who == "" || s.Error != "" && s.Tool != "start_review":
	case s.Tool == "assign_task", s.Tool == "send_session_message":
		l.rest = "to " + who
	case s.Tool == "start_review":
		l.rest = "by " + who
	}
	if s.SHA != "" {
		l.rest = strings.TrimSpace(l.rest + " " + short(s.SHA))
	}
	return l
}

// changes are the kept changes of the settings, the newest first.
func (v *CardView) changes() []model.Change {
	out := slices.Clone(v.Settings.Changes)
	slices.Reverse(out)
	return out
}

func changedBy(c *model.Change) string {
	by := c.By
	if by == "" {
		by = "a person on the site"
	}
	if c.Session != "" {
		by += " (" + model.ShortSession(c.Session) + ")"
	}
	return by
}

// moreSteps is how many steps are not in the log any more.
func moreSteps(l *model.Log) int { return l.StepCount - len(l.Steps) }
