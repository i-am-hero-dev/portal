package views

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/runner/model"
)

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

// flagLabel names what is missing: commits that never left the machine need
// more than a pull request.
func flagLabel(why string) string {
	if strings.HasPrefix(why, "needs ") {
		return "needs PR"
	}
	return "not delivered"
}

// PushedBranches are the branches the newest delivering run pushed without a
// pull request; one GitHub reported since shows as that instead.
func (d *RunsData) PushedBranches() []model.Delivery {
	for _, r := range d.Runs {
		if len(r.Deliveries) == 0 {
			continue
		}
		var out []model.Delivery
		for _, dl := range r.Deliveries {
			if dl.PRURL == "" && dl.NeedsPR == "" && !d.hasPR(dl.Repo+" "+dl.Branch) && !d.hasPR(dl.Repo+" *") {
				out = append(out, dl)
			}
		}
		return out // only the newest run that delivered anything
	}
	return nil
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
	// Name is the runner's name without the "(offline)" mark; Profiles are
	// the Claude logins it reported (see logins.go).
	Name     string
	Profiles []model.Profile
}

// MachineOptions lists the tenant's runners that are not revoked, online
// ones first, labelled "name" or "name (offline)".
func MachineOptions(rs []*model.Runner, now time.Time) []Machine {
	var on, off []Machine
	for _, r := range rs {
		switch {
		case r.RevokedAt != nil:
		case r.Online(now):
			on = append(on, Machine{ID: r.ID.Hex(), Label: r.Name, Name: r.Name, Profiles: r.Status.Profiles})
		default:
			off = append(off, Machine{ID: r.ID.Hex(), Label: r.Name + " (offline)", Name: r.Name, Profiles: r.Status.Profiles})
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

// Logins are the Claude logins the machines offer for one start.
func (d *RunsData) Logins() []LoginChoice { return LoginChoices(d.Machines) }

// runnerName is the label of a runner id among the machines, "" if absent.
func (d *RunsData) runnerName(id string) string {
	for _, m := range d.Machines {
		if m.ID == id {
			return m.Label
		}
	}
	return ""
}

// startsDanger reports whether Run agent, pressed now, starts in danger mode.
func (d *RunsData) startsDanger() bool {
	return d.dangerPicked() && !d.sandboxAllowed()
}

// sandboxAllowed: Run agent has every tool call allowed by its sandbox, so
// danger mode changes nothing for it.
func (d *RunsData) sandboxAllowed() bool { return model.SandboxAllowed(model.ModeAuto, d.Pipeline) }

// dangerPicked is what the approvals picker holds.
func (d *RunsData) dangerPicked() bool {
	if d.PickedDanger == "" {
		return d.DefaultDanger
	}
	return d.PickedDanger == model.DangerOn
}

// autoConfirm is the question before an agent run. For a task that came
// from outside it says so: the agent will act on someone else's words.
func autoConfirm(source string, danger bool) string {
	base := "Hand this task to an agent? It works in a container on one of your machines and opens a PR."
	if danger {
		base += " DANGER MODE: every tool call is allowed and nobody is asked."
	}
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
