package views

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// ago is how long ago t was.
func ago(t, now time.Time) string {
	switch d := now.Sub(t); {
	case d < time.Minute:
		return "just now"
	case d < 48*time.Hour:
		return span(d) + " ago"
	default:
		return strconv.Itoa(int(d.Hours()/24)) + " d ago"
	}
}

// span is a time under two days in one unit.
func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under a minute"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + " min"
	}
	return strconv.Itoa(int(d.Hours())) + " h"
}

// checked says what the last heartbeat found that started no run; "" when a run
// came after it, or when no run can start and the card says why.
func (v *CardView) checked(now time.Time) string {
	at := v.Settings.CheckedAt
	if at.IsZero() || v.blocked() || v.Status == orchestrator.StatusPaused || v.Status == orchestrator.StatusLimit || v.Last != nil && !at.After(v.Last.At) {
		return ""
	}
	switch n := v.Settings.CheckedKnown; n {
	case 0:
		return "checked " + ago(at, now) + ", nothing stuck, no run needed"
	case 1:
		return "checked " + ago(at, now) + ": 1 stuck item, already sent to a run, no new run"
	default:
		return "checked " + ago(at, now) + ": " + strconv.Itoa(n) + " stuck items, already sent to a run, no new run"
	}
}

// live says how its own run is doing.
func (v *CardView) live(now time.Time) string {
	l := v.Live
	on, stop := cmp.Or(l.Machine, "its computer"), ""
	if l.Others {
		on, stop = "another member's computer", ", only they can stop it"
	}
	switch {
	case l.Ended:
		return "its session: the agent has ended, the session closes by itself within 3 minutes"
	case l.Stopping:
		return "its session is stopping, waits for " + on
	case v.noPlace():
		return "waits for a free place on " + on + " since " + since(l.NoPlaceSince, now) + " (" + span(now.Sub(l.NoPlaceSince)) + "), the computer's limit of runs is reached" + stop
	case l.Machine == "":
		return "its session waits for a computer"
	case l.Others:
		return "its session is on another member's computer, only they can stop it"
	case l.Finishing:
		return "its session on " + l.Machine + " is ending"
	case l.Idle:
		return "session open since " + since(v.Session.At, now) + " on " + l.Machine + ", waits for the next event"
	default:
		return "running since " + v.Running.At.UTC().Format("15:04 UTC") + " on " + l.Machine + " (" + span(now.Sub(v.Running.At)) + ")"
	}
}

// noPlace: its next run has not begun, its computer has no free place for it.
func (v *CardView) noPlace() bool { return v.Live != nil && !v.Live.NoPlaceSince.IsZero() }

// status is the word at the title. To the rules a run that waits for a place is
// a live one, to a reader it does not run.
func (v *CardView) status() orchestrator.Status {
	if v.Status == orchestrator.StatusRunning && v.noPlace() {
		return orchestrator.StatusWaiting
	}
	return v.Status
}

// waitsNow: this run of the log is the one that waits for a place.
func (v *CardView) waitsNow(r *orchestrator.LoggedRun) bool {
	return r.Live && v.noPlace() && v.Last != nil && r.RunID == v.Last.RunID
}

// since is a time of today, or with its date.
func since(t, now time.Time) string {
	if t.UTC().Format(time.DateOnly) == now.UTC().Format(time.DateOnly) {
		return t.UTC().Format("15:04 UTC")
	}
	return t.UTC().Format("02 Jan 15:04 UTC")
}

// price is what its sessions cost today, "" while that is nothing. A run that goes
// on past midnight costs money on a day on which none began. The price of a run is
// that of those that began today and are over.
func (v *CardView) price() string {
	p := &v.Price
	if p.Ticks == 0 && p.TodayUSD == 0 {
		return ""
	}
	var runs string
	switch p.Ticks {
	case 0:
		return fmt.Sprintf("no run started today, %.2f USD so far for an earlier one", p.TodayUSD)
	case 1:
		runs = "1 run today"
	default:
		runs = strconv.Itoa(p.Ticks) + " runs today"
	}
	out := fmt.Sprintf("%s, %.2f USD so far", runs, p.TodayUSD)
	if p.Ended > 0 {
		out += fmt.Sprintf(" (%.3f per finished run)", p.EndedUSD/float64(p.Ended))
	}
	return out
}

// oldPrice is the same for the time when each event started a session of its own.
func (v *CardView) oldPrice() string {
	p := &v.Price
	if p.Runs == 0 {
		return ""
	}
	out := fmt.Sprintf("Before, with a new session for each: %.3f USD a run", p.RunUSD/float64(p.Runs))
	if day := p.PerDay(); day > 0 {
		out += fmt.Sprintf(", about %.2f USD in 24 hours", day)
	}
	return out + "."
}

func (v *CardView) hosted() string {
	return strconv.Itoa(v.Executors) + " of " + strconv.Itoa(v.Settings.Executors) + " running now"
}

func (v *CardView) taskSessions() string {
	n := len(v.Settings.Sessions)
	if n == 0 {
		return "none chosen for tasks"
	}
	return strconv.Itoa(v.busy(v.Settings.Sessions, "")) + " of " + strconv.Itoa(n) + " have a task here"
}

func (v *CardView) showReviewers() bool {
	return len(v.Settings.Sessions)+len(v.Settings.Reviewers)+v.Reviewing > 0 || v.HostsReviews
}

// reviewSessions names the hosted reviews first: open sessions are used when the
// runner hosts none.
func (v *CardView) reviewSessions() string {
	n, hosted := len(v.Settings.Reviewers), ""
	if v.HostsReviews || v.Reviewing > 0 {
		hosted = "hosted Codex: none now"
		if v.Reviewing > 0 {
			hosted = "hosted Codex: " + strconv.Itoa(v.Reviewing) + " running or waiting"
		}
	}
	switch {
	case n == 0 && hosted != "":
		return hosted
	case n == 0:
		return "none set aside, the sessions above also review"
	case hosted != "":
		hosted += " · open sessions: "
	}
	return hosted + strconv.Itoa(v.busy(v.Settings.Reviewers, reviewedBy)) + " of " + strconv.Itoa(n) + " are reviewing here"
}

// lastDid is what its newest run did, in one line, and whether it failed; "" on
// an older page of the log, where that run is not read.
func (v *CardView) lastDid() (did string, failed bool) {
	i := slices.IndexFunc(v.Log, func(r orchestrator.LoggedRun) bool { return r.RunID == v.Last.RunID })
	if i < 0 {
		return "", false
	}
	r := &v.Log[i]
	switch {
	case v.waitsNow(r):
		return "has not begun, waits for a free place", false
	case r.Live:
		return "still running", false
	case r.Failed != "":
		return "failed: " + r.Failed, true
	case r.Log == nil || !r.Log.Kept:
		return "no record of what it did", false
	case r.Log.Open:
		return "what it did is still being read", false
	}
	return summary(r.Log), false
}

func summary(l *model.Log) string {
	var did []string
	for i := range l.Steps {
		if s := &l.Steps[i]; s.Error == "" {
			w := stepLine(s)
			did = append(did, strings.Join(slices.DeleteFunc([]string{w.what, w.key, w.rest}, func(p string) bool { return p == "" }), " "))
		}
	}
	if len(did) == 0 {
		if l.Known() && l.StepCount == 0 {
			return "changed nothing"
		}
		return "see its row below"
	}
	named := did[:min(lastSteps, len(did))]
	out := strings.Join(named, ", ")
	if more := len(did) - len(named) + moreSteps(l); more > 0 {
		out += " and " + strconv.Itoa(more) + " more"
	}
	if l.Partial {
		out += " (may have done more)"
	}
	return out
}

// lastSteps is how many steps the line about the last run names.
const lastSteps = 2
