package views

import (
	"slices"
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
	Now    time.Time
	Error  string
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

// Flags are the "needs PR" reasons of the newest run whose PR has not
// appeared since (HERO-170): shown until GitHub reports a PR for the branch.
func (d *RunsData) Flags() []model.Delivery {
	var out []model.Delivery
	for _, r := range d.Runs {
		for _, dl := range r.Deliveries {
			repo := dl.Repo // GitHub and tags differ in case (HERO-212)
			if dl.NeedsPR != "" && !d.hasPR(repo+" "+dl.Branch) && !d.hasPR(repo+" *") {
				out = append(out, dl)
			}
		}
		if len(r.Deliveries) > 0 {
			break // only the newest run that delivered anything
		}
	}
	return out
}

// hasPR reports whether GitHub reported the "repo branch" PR, ignoring case.
func (d *RunsData) hasPR(want string) bool {
	return slices.ContainsFunc(d.PRs, func(p string) bool { return strings.EqualFold(p, want) })
}

// PRLinks are the PRs the newest delivering run opened.
func (d *RunsData) PRLinks() []model.Delivery {
	var out []model.Delivery
	for _, r := range d.Runs {
		for _, dl := range r.Deliveries {
			if dl.PRURL != "" && strings.HasPrefix(dl.PRURL, "https://github.com/") {
				out = append(out, dl)
			}
		}
		if len(r.Deliveries) > 0 {
			break
		}
	}
	return out
}

// Resumable is the newest finished hands-on run with a session, which
// "Resume" continues on the same machine (HERO-159).
func (d *RunsData) Resumable() *model.Run {
	for _, r := range d.Runs {
		if model.IsLive(r.State) {
			return nil
		}
		if r.Mode == model.ModeHandsOn && r.SessionID != "" {
			return r
		}
	}
	return nil
}

// WithFiles is the newest run that attached or skipped result files.
func (d *RunsData) WithFiles() *model.Run {
	for _, r := range d.Runs {
		if len(r.Files) > 0 || len(r.FilesSkipped) > 0 {
			return r
		}
	}
	return nil
}

// filesText is "2 files attached: a.md, b.txt · skipped: x.bin: type …".
func filesText(r *model.Run) string {
	var parts []string
	if n := len(r.Files); n > 0 {
		word := "files"
		if n == 1 {
			word = "file"
		}
		parts = append(parts, strconv.Itoa(n)+" "+word+" attached: "+strings.Join(r.Files, ", "))
	}
	if len(r.FilesSkipped) > 0 {
		parts = append(parts, "skipped: "+strings.Join(r.FilesSkipped, "; "))
	}
	return strings.Join(parts, " · ")
}

// Machine is one choice of the runs line's machine picker.
type Machine struct {
	ID, Label string
}

// MachineOptions lists the tenant's runners that are not revoked, online
// ones first, labelled "name" or "name (offline)".
func MachineOptions(rs []*model.Runner, now time.Time) []Machine {
	var on, off []Machine
	for _, r := range rs {
		switch {
		case r.RevokedAt != nil:
		case r.Online(now):
			on = append(on, Machine{ID: r.ID.Hex(), Label: r.Name})
		default:
			off = append(off, Machine{ID: r.ID.Hex(), Label: r.Name + " (offline)"})
		}
	}
	return append(on, off...)
}

// modeClass is the button class of a mode: primary for the project's
// default mode, else for auto (the usual hand-over).
func (d *RunsData) modeClass(mode string) string {
	def := d.DefaultMode
	if def == "" {
		def = model.ModeAuto
	}
	if mode == def {
		return "t-btn t-btn-pri"
	}
	return "t-btn"
}

// runnerName is the label of a runner id among the machines, "" if absent.
func (d *RunsData) runnerName(id string) string {
	for _, m := range d.Machines {
		if m.ID == id {
			return m.Label
		}
	}
	return ""
}

// autoConfirm is the question before an agent run. For a task that came
// from outside it says so: the agent will act on someone else's words.
func autoConfirm(source string) string {
	base := "Hand this task to an agent? It works in a container on one of your machines and opens a PR."
	if source == "" {
		return base
	}
	return "This task came from outside (" + sourceChip(source) + "), not from you: the agent will act on someone else's words. " + base
}

// sourceChip is the source as the chip and the confirm show it: one line,
// at most 40 characters (the kind is a fixed word, but the page does not
// rely on that).
func sourceChip(source string) string {
	s := strings.Join(strings.Fields(source), " ")
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "..."
	}
	return s
}
