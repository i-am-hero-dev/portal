package tierpredict

import (
	"strings"

	"iamhero.dev/internal/tasktier"
)

// resolveMixed turns the model's split into a single tier. A task whose work
// mixes tiers takes the strictest tier of the proposed parts, decided by code
// from the set's flags (see tasktier.Set.Strictest), not by the model and not
// by the owner. The strictest tier can only add checks to the task, never skip
// one, so no question is needed. The parts stay on the answer, for the run and
// the tier history to show; no subtasks are created from them.
// How a mixed answer was resolved; fixed words, so they can go to a log.
const (
	ResolvedStrictest    = "strictest"
	ResolvedNoCover      = "no_cover"
	ResolvedPartNotInSet = "part_not_in_set"
)

func resolveMixed(a *Answer, set tasktier.Set) *Answer {
	if len(a.Parts) == 0 {
		return a
	}
	names := make([]string, 0, len(a.Parts))
	for _, p := range a.Parts {
		if !containsName(names, p.Tier) {
			names = append(names, p.Tier)
		}
	}
	strictest, ok := set.Strictest(names)
	resolution := ResolvedStrictest
	reason := "mixed: " + strings.Join(names, " + ") + ", took the strictest (" + strictest + ")"
	if !ok {
		resolution = ResolvedNoCover
		for _, n := range names {
			if _, found := set.Find(n); !found {
				resolution = ResolvedPartNotInSet
			}
		}
		// No tier holds back everything the parts need, and a tier that holds
		// back less than one part would weaken a gate. The task gets no
		// predicted tier, which gates treat as unknown and hold.
		reason = "mixed: " + strings.Join(names, " + ") + ", no single tier holds back all of them, so none is predicted"
	}
	if a.Reason != "" {
		reason += ". " + a.Reason
	}
	return &Answer{Tier: strictest, Parts: a.Parts, Reason: reason, Resolution: resolution}
}

func containsName(names []string, n string) bool {
	for _, x := range names {
		if x == n {
			return true
		}
	}
	return false
}
