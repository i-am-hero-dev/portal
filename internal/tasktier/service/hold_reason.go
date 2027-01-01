package service

import (
	"strings"

	"iamhero.dev/internal/tasktier"
)

// holdReason is why the effective tier does not allow a merge, "" when it does.
func holdReason(e *tasktier.Effective, cls *tasktier.Classification) string {
	names := strings.Join(e.Names, ", ")
	switch {
	case len(e.NotInSet) > 0:
		return tasktier.HoldPrefix + ": tier " + strings.Join(e.NotInSet, ", ") + " is not in the current set, which counts as no tier"
	case !e.Known:
		return tasktier.HoldPrefix + ": the task has no tier (nothing predicted and the diff matches no tier's paths); set one on the task page"
	case e.Flags.Split:
		return tasktier.HoldPrefix + ": tier " + names + " must be split into subtasks" + hitList(e, cls) + guessed(e)
	case !e.Flags.Automerge && e.Flags.PersonCheck:
		return tasktier.HoldPrefix + ": tier " + names + " does not allow auto-merge" + hitList(e, cls) + guessed(e)
	}
	return ""
}

// guessed says that no path made the tier, and who can change it.
func guessed(e *tasktier.Effective) string {
	if e.From != tasktier.FromPredicted {
		return ""
	}
	return " (only a guess: the diff matches no tier's paths; the owner can set another tier on the task page)"
}

// sessionReason is why a tier that holds nothing else leaves the merge to a session, ""
// when iamhero merges by itself.
func sessionReason(e *tasktier.Effective, cls *tasktier.Classification) string {
	if e.Flags.Automerge || holdReason(e, cls) != "" {
		return ""
	}
	return "tier " + strings.Join(e.Names, ", ") + " does not allow auto-merge" + hitList(e, cls) + guessed(e)
}

// hitList names up to three changed files and their tier, so the owner sees
// what made the tier what it is. Only the actual set has files to show.
func hitList(e *tasktier.Effective, cls *tasktier.Classification) string {
	if e.From != tasktier.FromActual {
		return ""
	}
	var parts []string
	for _, n := range cls.Names {
		for _, f := range cls.Files[n] {
			if len(parts) == 3 {
				break
			}
			parts = append(parts, f+" is tier "+n)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}
