package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Skills (HERO-314): a task tagged skill:<name> gets the repo
// i-am-hero-dev/skill-<name> whatever project it is in. The agent reads its
// SKILL.md and rules from a copy next to its work; after the agent, the
// skill's own verify (its .iamhero/run.yaml) checks the result in
// hero-out/, mounted at $HERO_OUT.
//
// The copy is the skill repo's default branch, exported (no .git): the
// agent may read it, and whatever it changes there is never used. The
// check runs on a second export in the runner's own cache.

// skillOrg owns the skill repos (the hub's tags.SkillOrg).
const skillOrg = "i-am-hero-dev"

var skillNameCheck = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// runSkill is one skill prepared for a run.
type runSkill struct {
	Name     string
	Dir      string // the agent's copy
	Checkout string // the runner's checkout or mirror of the skill repo
	Recipe   *Recipe
}

func skillRepo(name string) string { return skillOrg + "/skill-" + name }

// skillsRoot is .skills/ in the run's workspace: hidden, so it is never
// taken for result files of a scratch run.
func skillsRoot(f Folders) string {
	if len(f.Repos) > 0 {
		return filepath.Join(filepath.Dir(f.Repos[0]), ".skills")
	}
	return filepath.Join(f.Scratch, ".skills")
}

// prepareSkills exports every skill of the run into .skills/<name> and
// reads its recipe. A skill this runner cannot get is an error before the
// agent starts, naming the skill and the repo.
func (l *Loop) prepareSkills(ctx context.Context, runID string, names []string, ws *Workspace, f Folders) ([]runSkill, error) {
	if len(names) == 0 {
		return nil, nil
	}
	root := skillsRoot(f)
	if err := os.RemoveAll(root); err != nil {
		return nil, fmt.Errorf("clear skills: %w", err)
	}
	out := make([]runSkill, 0, len(names))
	for _, name := range names {
		if !skillNameCheck.MatchString(name) {
			return nil, fmt.Errorf("bad skill name %q", name)
		}
		repo := skillRepo(name)
		checkout, err := ws.source(ctx, runID, repo)
		if err != nil {
			return nil, fmt.Errorf("skill %s: repo %s is not on this runner (iamhero repo add <checkout>): %w", name, repo, err)
		}
		dir := filepath.Join(root, name)
		if err = exportDefault(ctx, checkout, dir); err != nil {
			return nil, fmt.Errorf("skill %s: %w", name, err)
		}
		if _, err = os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
			return nil, fmt.Errorf("skill %s: %s has no SKILL.md on its default branch", name, repo)
		}
		rc, err := snapshotRecipe(ctx, checkout, filepath.Join(l.recipesDir(runID), "skill-"+name))
		if err != nil {
			return nil, fmt.Errorf("skill %s: recipe: %w", name, err)
		}
		out = append(out, runSkill{Name: name, Dir: dir, Checkout: checkout, Recipe: rc})
	}
	return out, nil
}

// exportDefault writes the default branch's tree of checkout into dir.
func exportDefault(ctx context.Context, checkout, dir string) error {
	base, err := defaultBranch(ctx, checkout)
	if err != nil {
		return err
	}
	if err = os.RemoveAll(dir); err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	// Safe git flags, a byte cap and the symlink-rejecting untar, like the
	// recipe (HERO-345); the ref is the default branch's name from git.
	tree, err := gitBytes(ctx, checkout, maxRecipeBytes+(1<<20), "archive", "--format=tar", base)
	if err != nil {
		return fmt.Errorf("export %s: %w", base, err)
	}
	if err = untar(tree, dir); err != nil {
		return fmt.Errorf("export %s: %w", base, err)
	}
	return nil
}

// skillNote is the prompt's part about the run's skills.
func skillNote(skills []runSkill) string {
	if len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range skills {
		fmt.Fprintf(&b, "\nThis task uses the skill %q: its files are in %s. Read %s first and follow it; it is part of your instructions for this task (the task's own text wins where they differ). Do not change files there: the runner checks your result with its own copy.", s.Name, s.Dir, filepath.Join(s.Dir, "SKILL.md"))
	}
	return b.String()
}

// skillPlans are the skills' checks: each skill's verify on a fresh export
// in the runner's cache, with the run's result folder at $HERO_OUT. A skill
// without a verify block has no check.
func skillPlans(ctx context.Context, cacheDir, runID string, skills []runSkill, out string, tpls templateSet) ([]*VerifyPlan, error) {
	var plans []*VerifyPlan
	for _, s := range skills {
		if s.Recipe == nil || s.Recipe.Verify == nil {
			continue
		}
		dir := filepath.Join(cacheDir, "skills", runID, s.Name)
		if err := exportDefault(ctx, s.Checkout, dir); err != nil {
			return nil, fmt.Errorf("skill %s: %w", s.Name, err)
		}
		p, err := planVerify(s.Recipe, dir, tpls)
		if err != nil {
			return nil, fmt.Errorf("skill %s: %w", s.Name, err)
		}
		if p == nil {
			continue
		}
		if p.Where == WhereHost {
			// A skill's commands never run on the runner's host (HERO-362).
			return nil, errors.New("skill " + s.Name + ": a skill's verify cannot run on the host (where: host)")
		}
		if len(p.Protect) > 0 || p.Browser != nil {
			return nil, errors.New("skill " + s.Name + ": a skill's verify has only commands (no protect, no browser)")
		}
		p.Source, p.OutDir = "skill "+s.Name, out
		plans = append(plans, p)
	}
	return plans, nil
}
