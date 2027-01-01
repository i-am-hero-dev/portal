package service

import (
	"slices"

	"iamhero.dev/internal/orchestrator/model"
)

// maxTakenOut is how many taken out sessions are remembered, the newest ones.
const maxTakenOut = 100

// takenOut is what a save of a person leaves taken out: what was before and what this
// one removes, without what it chooses.
func takenOut(old *model.Settings, in *Input) []string {
	chosen := slices.Concat(in.Sessions, in.Reviewers)
	out := once(slices.Concat(old.TakenOut, old.Sessions, old.Reviewers))
	out = slices.DeleteFunc(out, func(id string) bool { return slices.Contains(chosen, id) })
	return out[max(0, len(out)-maxTakenOut):]
}
