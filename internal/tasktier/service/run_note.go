package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Limits on the note: it goes into an agent's prompt, so it stays a few lines
// however large the owner's set is.
const (
	noteMaxTiers = 6
	noteMaxPaths = 6
	noteMaxTests = 500 // bytes; the runner cuts a long note, and a cut command is a wrong one
)

// RunNote is the one line an auto run's prompt carries about the task's tier:
// the tier in force, what to run before the hand-over and the paths that belong
// to the other tiers, so the agent knows before it edits which files change the
// task's kind. It is built from
// the set in code, never from task text. Empty when the task has no tier (no
// confirmed repo) or the set has no path rules.
//
// tests says who runs the tests of the change (tasktier.Effective.TestsScope).
func (s *Service) RunNote(ctx context.Context, t *model.Task) (note, tests string, err error) {
	v, err := s.TaskView(ctx, t)
	if err != nil {
		return "", "", err
	}
	if !v.Effective.Applies {
		return "", "", nil
	}
	set, err := s.Active(ctx, t.ProjectID)
	if err != nil {
		return "", "", err
	}
	return runNote(&v.Effective, set.Set, v.Gates, v.Values.Predicted), v.Effective.TestsScope(), nil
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
	cut := false // some rules are not in the note
	for i := range set {
		tier := &set[i]
		if own[tier.Name] || len(tier.Paths) == 0 {
			continue
		}
		if len(others) == noteMaxTiers {
			cut = true
			continue
		}
		paths, more := tier.Paths, ""
		if len(paths) > noteMaxPaths {
			more = fmt.Sprintf(" and %d more", len(paths)-noteMaxPaths)
			paths, cut = paths[:noteMaxPaths], true
		}
		only := ""
		if tier.WholeDiff {
			only = " (only when nothing else changes)"
		}
		others = append(others, tier.Name+tierEffects(tier, gates)+only+": "+strings.Join(paths, ", ")+more)
	}
	head := "Task tier: not decided yet."
	switch {
	case eff.Known && len(eff.Names) > 0:
		head = "Task tier: " + shortNames(eff.Names) + "."
	case predicted != "":
		head = "Task tier: predicted " + predicted + ", not confirmed yet (the diff is read at merge or review)."
	}
	head += testsNote(eff, set, predicted)
	if len(others) == 0 {
		return head
	}
	const say = "%s Paths of other tiers%s: %s. If you must change them, say so in report_progress."
	list := strings.Join(others, "; ")
	incomplete := ""
	if cut || len(fmt.Sprintf(say, head, incomplete, list)) > proto.MaxTierNote {
		// Said before the list: the runner cuts the end.
		incomplete = " (not all of them: read the full rules in get_project)"
	}
	return fmt.Sprintf(say, head, incomplete, list)
}

// shortNames lists a few tiers: the runner cuts the end of a long note, and the
// instructions come after the names.
func shortNames(names []string) string {
	if len(names) <= noteMaxTiers {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more (get_task names them)", strings.Join(names[:noteMaxTiers], ", "), len(names)-noteMaxTiers)
}

// testsNote says what to run before the hand-over. Empty when no tier of the set
// names tests: then the project's own rules hold and nothing is said.
//
// The tier is a guess until the diff is read, which is after the hand-over. So
// the agent compares its diff with the tiers itself, whatever its tier says.
func testsNote(eff *tasktier.Effective, set tasktier.Set, predicted string) string {
	if !slices.ContainsFunc(set, func(t tasktier.Tier) bool { return t.Tests != nil }) { //nolint:gocritic // a set has a handful of tiers
		return ""
	}
	const (
		name  = " with the result in the \"verified\" of report_progress."
		check = " When your diff is done, compare it with the tiers of get_project (describe, paths): if it fits another tier too, also run the tests of that one." +
			" The full suite is the project's CI, after the push; do not run it yourself unless a tier names it."
	)
	var own string
	switch cmd := eff.Tests; {
	case cmd == nil:
		own = " Its tests before the hand-over: the project's own rules."
	case len(*cmd) > noteMaxTests:
		own = " Before the hand-over run the commands in tier.tests of get_task and name them" + name
	case *cmd == "":
		own = " This tier needs no tests before the hand-over."
	default:
		own = " Before the hand-over run `" + *cmd + "` and name it" + name
	}
	if eff.TestsRules {
		own += " Run the tests that the project's own rules ask for as well."
	}
	return own + check + qualifyNote(eff, set, predicted)
}

// qualifyNote says when a diff does not have a tier although it touches its paths, and
// which tests then still count. Empty for a set without such rules. The fallback is that of
// the predicted tier, whatever an earlier diff had; a tier the owner set is never replaced.
func qualifyNote(eff *tasktier.Effective, set tasktier.Set, predicted string) string {
	var note string
	if slices.ContainsFunc(set, func(t tasktier.Tier) bool { return t.WholeDiff }) { //nolint:gocritic // a set has a handful of tiers
		note = " A tier with whole_diff fits only when every changed file matches its paths."
	}
	if t, ok := set.Find(predicted); ok && t.Unmatched != "" && eff.From != tasktier.FromOwner {
		note += " When no tier's paths fit your diff, also run the tests of the tier " + t.Unmatched + "."
	}
	return note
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
