package service

import (
	"context"
	"fmt"
	"strings"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Limits on the note: it goes into an agent's prompt, so it stays a few lines
// however large the owner's set is.
const (
	noteMaxTiers = 6
	noteMaxPaths = 6
)

// RunNote is the one line an auto run's prompt carries about the task's tier:
// the tier in force and the paths that belong to the other tiers, so the agent
// knows before it edits which files change the task's kind. It is built from
// the set in code, never from task text. Empty when the task has no tier (no
// confirmed repo) or the set has no path rules.
func (s *Service) RunNote(ctx context.Context, t *model.Task) (string, error) {
	v, err := s.TaskView(ctx, t)
	if err != nil {
		return "", err
	}
	if !v.Effective.Applies {
		return "", nil
	}
	set, err := s.Active(ctx, t.ProjectID)
	if err != nil {
		return "", err
	}
	return runNote(&v.Effective, set.Set, v.Gates, v.Values.Predicted), nil
}

// runNote is RunNote's pure part. Each other tier is tagged by what its flags
// really do, so the line never promises a check a tier does not make: with the
// gates on, a tier that does not allow auto-merge holds a PR at merge, and one
// with person_check makes a person close the task.
func runNote(eff *tasktier.Effective, set tasktier.Set, gates bool, predicted string) string {
	own := map[string]bool{}
	for _, n := range eff.Names {
		own[n] = true
	}
	var others []string
	for i := range set {
		tier := &set[i]
		if own[tier.Name] || len(tier.Paths) == 0 || len(others) == noteMaxTiers {
			continue
		}
		paths := tier.Paths
		if len(paths) > noteMaxPaths {
			paths = paths[:noteMaxPaths]
		}
		others = append(others, tier.Name+tierEffects(tier, gates)+": "+strings.Join(paths, ", "))
	}
	head := "Task tier: not decided yet."
	switch {
	case eff.Known && len(eff.Names) > 0:
		head = "Task tier: " + strings.Join(eff.Names, ", ") + "."
	case predicted != "":
		head = "Task tier: predicted " + predicted + ", not confirmed yet (the diff is read at merge or review)."
	}
	if len(others) == 0 {
		return head
	}
	return fmt.Sprintf("%s Paths of other tiers: %s. If you must change them, say so in report_progress.", head, strings.Join(others, "; "))
}

// tierEffects is " (held at merge, a person closes)" for what a tier's flags
// do while the gates are on, and "" otherwise.
func tierEffects(t *tasktier.Tier, gates bool) string {
	if !gates {
		return ""
	}
	var fx []string
	if t.Split || !t.Automerge {
		fx = append(fx, "a PR is held at merge")
	}
	if t.PersonCheck {
		fx = append(fx, "a person closes the task")
	}
	if len(fx) == 0 {
		return ""
	}
	return " (" + strings.Join(fx, ", ") + ")"
}
