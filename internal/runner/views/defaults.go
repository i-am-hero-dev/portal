package views

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"iamhero.dev/internal/runner/model"
)

// defaultMachine names a default's machine among the runners.
func defaultMachine(d *model.RunDefault, rs []*model.Runner) string {
	if d.RunnerID == nil {
		return "any"
	}
	for _, r := range rs {
		if r.ID == *d.RunnerID {
			if r.RevokedAt != nil {
				return r.Name + " (revoked)"
			}
			return r.Name
		}
	}
	return "unknown"
}

// modeLabel is how a default mode reads on the page ("agent" for auto).
func modeLabel(mode string) string {
	switch mode {
	case "", model.ModeAuto:
		return "agent"
	}
	return mode
}

// defaultRepoLabel is how a default repo reads on the page ("none": the project's only repo, else scratch; HERO-304).
func defaultRepoLabel(d *model.RunDefault) string {
	if d.DefaultRepo == "" {
		return "none: the only repo, else scratch"
	}
	return d.DefaultRepo
}

// formDefault is the saved defaults of the project the form shows: the one
// picked (or kept after a save), else the first. Nil when it has none, so
// the form starts empty for a project without defaults (HERO-276).
func formDefault(data *PageData) (project string, cur *model.RunDefault) {
	for _, k := range data.ProjectKeys {
		if k == data.DefaultsProject {
			project = k
		}
	}
	if project == "" && len(data.ProjectKeys) > 0 {
		project = data.ProjectKeys[0]
	}
	for _, d := range data.Defaults {
		if d.ProjectKey == project {
			cur = d
		}
	}
	if cur == nil {
		cur = &model.RunDefault{}
	}
	if sent := data.DefaultsPicked; sent != nil {
		c := *cur
		c.Mode, c.RunnerID, c.DefaultRepo, c.Pipeline = sent.Mode, sent.RunnerID, sent.DefaultRepo, sent.Pipeline
		cur = &c
	}
	return project, cur
}

func runnerIs(cur *model.RunDefault, r *model.Runner) bool {
	return cur.RunnerID != nil && *cur.RunnerID == r.ID
}

// autoMergeLabel is the row's auto-merge part; nothing while it is off, the
// default, so most rows stay as short as before (HERO-171).
func autoMergeLabel(d *model.RunDefault) string {
	if d.AutoMerge && len(d.RequiredChecks) > 0 {
		return " · auto-merge on, requires " + strings.Join(d.RequiredChecks, ", ")
	}
	if d.AutoMerge {
		return " · auto-merge on"
	}
	return ""
}

// reviewEveryLabel is the row's part about reviewing hand-overs; nothing while off.
func reviewEveryLabel(d *model.RunDefault) string {
	if d.ReviewEvery {
		return " · reviews every hand-over"
	}
	return ""
}

// pipelineChoices lists the pipelines the owner can pick for a project: the
// built-in one, every pipeline a paired runner announces, and the saved one
// even when no runner announces it now (it keeps showing instead of silently
// turning into "built in"). Sorted, without repeats.
func pipelineChoices(data *PageData, saved string) []string {
	seen := map[string]bool{model.DefaultPipeline: true}
	out := []string{model.DefaultPipeline}
	add := func(p string) {
		if p != "" && !model.OnlyByHub(p) && !seen[p] { // those are never picked
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, r := range data.Runners {
		if r.RevokedAt != nil {
			continue
		}
		for _, p := range model.RunnerPipelines(r) {
			add(p)
		}
	}
	add(saved)
	sort.Strings(out[1:])
	return out
}

// pipelineLabel is the row's pipeline part; nothing while the built-in one is
// in use, so most rows stay as short as before.
func pipelineLabel(d *model.RunDefault) string {
	if d.Pipeline == "" {
		return ""
	}
	return " · pipeline " + d.Pipeline
}

// approvalRulesLabel is the row's rules part; nothing without rules.
func approvalRulesLabel(d *model.RunDefault) string {
	switch n := len(d.ApprovalRules); n {
	case 0:
		return ""
	case 1:
		return " · 1 approval rule"
	default:
		return fmt.Sprintf(" · %d approval rules", n)
	}
}

// autoMergeChecked and reviewChecked keep the boxes as ticked when saving failed.
func (d *PageData) autoMergeChecked(cur *model.RunDefault) bool {
	if d.DefaultsErr != "" {
		return d.AutoMergePicked
	}
	return cur.AutoMerge
}

func (d *PageData) reviewChecked(cur *model.RunDefault) bool {
	if d.DefaultsErr != "" {
		return d.ReviewPicked
	}
	return cur.ReviewEvery
}

// dangerChecked keeps the box as ticked when saving failed.
func (d *PageData) dangerChecked(cur *model.RunDefault) bool {
	if d.DefaultsErr != "" {
		return d.DangerPicked
	}
	return cur.Danger
}

// approvalsText keeps the rules as typed when saving them failed.
func approvalsText(data *PageData, cur *model.RunDefault) string {
	if data.DefaultsErr != "" {
		return data.ApprovalsText
	}
	return strings.Join(cur.ApprovalRules, "\n")
}

// goalRulesLabel is the row's session rules part; nothing without rules.
func goalRulesLabel(d *model.RunDefault) string {
	if d.GoalRules == "" {
		return ""
	}
	return " · session rules"
}

// goalRulesText keeps the session rules as typed when saving them failed.
func goalRulesText(data *PageData, cur *model.RunDefault) string {
	if data.DefaultsErr != "" {
		return data.GoalRulesText
	}
	return cur.GoalRules
}

// lendLabel is the row's GitHub part; nothing while the connection is only the
// person's own.
func lendLabel(d *model.RunDefault) string {
	if len(d.LendRepos) == 0 {
		return ""
	}
	return " · my GitHub: other members may use it, and read its new issues and PRs, in " + strings.Join(d.LendRepos, ", ")
}

// lendable are the project's repos under the GitHub accounts the person
// connected: the ones they can open to other members.
func lendable(data *PageData, project string) []string {
	var out []string
	for _, repo := range data.ProjectRepos[project] {
		owner, _, _ := strings.Cut(repo, "/")
		if slices.ContainsFunc(data.GitHubAccounts, func(a string) bool { return strings.EqualFold(a, owner) }) {
			out = append(out, repo)
		}
	}
	return out
}

// sendsUnticked reports whether the repo's issues reach the tenant's inbox
// without a tick: the viewer, whose connection it is, added it.
func (d *PageData) sendsUnticked(project, repo string) bool {
	return slices.Contains(d.AddedRepos[project], repo)
}

// lent reports whether the repo's box is ticked: as sent after a failed save.
func (d *PageData) lent(cur *model.RunDefault, repo string) bool {
	if d.DefaultsErr != "" {
		return slices.Contains(d.LendPicked, repo)
	}
	return slices.Contains(cur.LendRepos, repo)
}

// checksText keeps the check names as typed when saving failed.
func (d *PageData) checksText(cur *model.RunDefault) string {
	if d.DefaultsErr != "" {
		return d.ChecksText
	}
	return strings.Join(cur.RequiredChecks, ", ")
}
