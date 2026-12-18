package views

import (
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/runner/model"
)

// RunsData is the data of the task page's Runs line.
type RunsData struct {
	TaskID string
	// Runs are the task's last runs, newest first.
	Runs []*model.Run
	// ForAgent: the task has the agent context, so it can be run.
	ForAgent bool
	// Machines are the paired runners for the machine choice, online first.
	Machines []Machine
	// DefaultMode and DefaultRunner are the project's run defaults
	// (HERO-196): the mode button shown as primary, the machine preselected.
	DefaultMode, DefaultRunner string
	// PRs of the task: "owner/name branch" from GitHub, "owner/name *"
	// from PR links added to the task.
	PRs []string
	// Source is where the task came from when it is not the owner's own
	// words ("email", "github-issue"...); "" otherwise. The Run buttons
	// show it (HERO-263).
	Source string
	// Check: the task is tagged for the read-only check pipeline; the Run
	// button reads "Review" and no Take over is offered (a review run has
	// no work to continue).
	Check bool
	Now   time.Time
	Error string
	// MissingPipeline is the pipeline of the queued run that no paired
	// machine has, so the run line says why it waits; "" otherwise.
	MissingPipeline string
}

// PipelineMissing returns the pipeline the queued auto run r asks for when
// none of the machines (revoked ones aside) has it, else "".
func PipelineMissing(r *model.Run, machines []*model.Runner) string {
	if r == nil || r.State != model.RunQueued {
		return ""
	}
	p := model.PipelineOf(r)
	if p == "" {
		return ""
	}
	for _, m := range machines {
		if m.RevokedAt == nil && m.HasPipeline(p) {
			return ""
		}
	}
	return p
}

// Empty: nothing to show (not an agent task and no runs ever), so the
// line is not rendered at all (empty-state rule).
func (d *RunsData) Empty() bool { return !d.ForAgent && len(d.Runs) == 0 && d.Error == "" }

// Live is the task's live run, or nil.
func (d *RunsData) Live() *model.Run {
	if len(d.Runs) > 0 && model.IsLive(d.Runs[0].State) {
		return d.Runs[0]
	}
	return nil
}

// Last is the newest finished run, or nil.
func (d *RunsData) Last() *model.Run {
	for _, r := range d.Runs {
		if !model.IsLive(r.State) {
			return r
		}
	}
	return nil
}

// runStateLabel spells a state for people.
func runStateLabel(r *model.Run) string {
	switch r.State {
	case model.RunWaiting:
		return "waiting for you"
	case model.RunRunning:
		if r.CancelRequested {
			return "stopping"
		}
	}
	return r.State
}

// runStateChip is the chip colour of a state.
func runStateChip(state string) string {
	switch state {
	case model.RunRunning, model.RunPreparing:
		return "t-c-teal"
	case model.RunWaiting:
		return "t-s-amber"
	case model.RunFailed:
		return "t-s-red"
	case model.RunCleaned:
		return "t-c-green"
	}
	return "t-c-gray"
}

// ago is "12s ago" / "5m ago" / a date.
func ago(t time.Time, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s ago"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m ago"
	}
	return t.UTC().Format("2006-01-02 15:04")
}

// workspace says what the run prepares: "scratch" or "repo a/b, c/d".
func workspace(r *model.Run) string {
	w := "scratch"
	if len(r.Repos) > 0 {
		w = "repo " + strings.Join(r.Repos, ", ")
		if r.RepoFromDefault {
			w += " (project default)" // the task named none (HERO-183)
		}
	}
	if len(r.Skills) > 0 {
		w += " + skill " + strings.Join(r.Skills, ", ") // HERO-314
	}
	return w
}
