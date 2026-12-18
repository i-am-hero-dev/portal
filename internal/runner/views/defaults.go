package views

import (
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

// pipelineChoices lists the pipelines the owner can pick for a project: the
// built-in one, every pipeline a paired runner announces, and the saved one
// even when no runner announces it now (it keeps showing instead of silently
// turning into "built in"). Sorted, without repeats.
func pipelineChoices(data *PageData, saved string) []string {
	seen := map[string]bool{model.DefaultPipeline: true}
	out := []string{model.DefaultPipeline}
	add := func(p string) {
		if p != "" && !seen[p] {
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
