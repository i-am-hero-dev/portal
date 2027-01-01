package views

import (
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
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
	// Refused are the hosted sessions the viewer cannot take over, by run id.
	Refused map[string]model.Refusal
	// DefaultMode and DefaultRunner are the project's run defaults
	// (HERO-196): the mode button shown as primary, the machine preselected.
	DefaultMode, DefaultRunner string
	// DefaultDanger: the project starts agent runs in danger mode.
	DefaultDanger bool
	// PickedDanger is what the approvals picker held when the card was
	// redrawn; "" is the project's default.
	PickedDanger string
	// Pipeline is what Run agent would use now; "" = the default pipeline.
	Pipeline string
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
	if r == nil || r.State != model.RunQueued || r.Others {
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

// runStateParts is the state as a short chip and the sentence beside it.
func runStateParts(r *model.Run) (label, why string) {
	if r.StopStuck() && !r.Others {
		return runStateLabel(r), model.StopStuckReason
	}
	label, why, _ = strings.Cut(runStateLabel(r), " — ")
	return label, why
}

// runStateShort is the state for a line with no room for the sentence.
func runStateShort(r *model.Run) string {
	if r.WaitsForLimit() {
		return "limit until " + r.Limit.Clock()
	}
	if r.HeldAtLimit(utc.Now()) {
		return "limit until " + r.Held.Clock()
	}
	return runStateLabel(r)
}

// noPlaceLabel is the state of a run for which waitsForPlace holds.
const noPlaceLabel = "waits for a free place"

// waitsForPlace: the next turn of an orchestrator has not begun, its computer is full.
func waitsForPlace(r *model.Run) bool {
	_, waits := r.WaitsForPlace(utc.Now())
	return waits && r.RecoveryLabel() == ""
}

// runStateLabel spells a state for people.
func runStateLabel(r *model.Run) string {
	if label := r.LimitLabel(); label != "" && r.State == model.RunQueued {
		if r.PinnedRunnerID == nil {
			label += ", or for another computer"
		}
		return "queued — " + label + "; it starts by itself"
	} else if label != "" {
		return "at its limit — " + label + ", it goes on by itself"
	}
	if r.Others {
		return othersStateLabel(r)
	}
	// Before the keeper label: its Retry is no help for a session that must end.
	if r.StopStuck() {
		return model.StopStuckLabel
	}
	if label := r.RecoveryLabel(); label != "" && !r.CancelRequested {
		return label + " — " + model.RecoveryReason(r.KeeperIssue)
	}
	if waitsForPlace(r) {
		return noPlaceLabel
	}
	if r.Hosted.Seq > 0 && !r.CancelRequested {
		if label := r.HostedLabel(false); label != "" {
			return label
		}
	}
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

// othersStateLabel is the state of a run on another member's machine: the
// reader cannot act on it, so what asks for a person asks for its owner.
func othersStateLabel(r *model.Run) string {
	if !model.IsLive(r.State) {
		return r.State
	}
	hosted := r.HostedLabel(false)
	switch {
	case r.CancelRequested:
		return "stopping"
	case r.StopStuck(), r.State == model.RunWaiting, r.RecoveryLabel() != "", strings.Contains(hosted, "you"):
		return "waits for its owner"
	case waitsForPlace(r):
		return noPlaceLabel
	case r.Hosted.Seq > 0 && hosted != "":
		return hosted
	}
	return r.State
}

// runStateChip is the chip colour of a state.
func runStateChip(state string) string {
	switch state {
	case model.RunRunning, model.RunPreparing:
		return "t-c-teal"
	case model.RunWaiting, model.RunOffline:
		return "t-s-amber"
	case model.RunFailed:
		return "t-s-red"
	case model.RunCleaned:
		return "t-c-green"
	}
	return "t-c-gray"
}

// runChip is the chip colour of a run: its state's, or amber while its stop
// keeps failing, whatever the state.
func runChip(r *model.Run) string {
	if r.StopStuck() {
		return "t-s-amber"
	}
	if r.WaitsForLimit() {
		return "t-c-gray" // nobody has to do anything
	}
	if waitsForPlace(r) {
		return "t-s-out"
	}
	return runStateChip(r.State)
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
