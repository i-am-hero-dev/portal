package release

import (
	"slices"

	"iamhero.dev/internal/release/model"
)

func (r *reviews) findFrees(f *Facts, all []Standing) {
	var pos map[string]int
	for i := range all {
		s := &all[i]
		if !s.Approved() || s.Hold != nil || s.Alone || s.MayShip || s.Block != nil {
			continue
		}
		if pos == nil {
			pos = f.Line.Positions()
		}
		under := r.has(pos, i)
		for _, key := range s.Own {
			frees, after := false, (*model.Commit)(nil)
			for at := range i {
				b := &all[at]
				if b.Block == nil {
					continue
				}
				lifts := r.lifts(key, b, at, len(all)-1)
				// Any later ok of the task answers for one that needs no review of its own.
				reaches := under[at] || r.needsNoReview(at) && !r.refused(key, at)
				if lifts && reaches {
					frees = true
				} else if after == nil {
					after = b.Commit
				}
			}
			if frees {
				s.Frees = append(s.Frees, Freed{TaskKey: key, After: after})
			}
		}
	}
}

// lifts reports whether an ok of the task at a commit built on the held one at i
// lets it ship in a release of j. For a commit without a task it is the ok of a fix,
// see placeAlone. One of several tasks must miss nothing of the others.
func (r *reviews) lifts(key string, s *Standing, i, j int) bool {
	if !s.Block.Approvable() || !slices.Contains(s.Tasks, key) {
		return false
	}
	if s.Alone {
		return s.Block.Reason == ReasonBack
	}
	others := slices.DeleteFunc(slices.Clone(s.Tasks), func(k string) bool { return k == key })
	return len(others) == 0 || r.blockOf(others, i, j) == nil
}
