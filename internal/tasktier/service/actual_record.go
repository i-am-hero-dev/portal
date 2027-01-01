package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// RecordActual stores an actual set computed from a diff. A new sha or a new
// set version is a fact the history keeps even with the same names, so those
// are recorded; only an entry identical to the last one (same kind, names,
// state, shas and version) is skipped, which makes a retried activity safe.
//
// a.Version is the version of the rule set the names were computed under; the
// caller passes the snapshot it classified with. Only when it is empty does
// the set active now stand in, so a set edited between the diff read and this
// write cannot relabel the history.
//
// The input is normalised and validated before it is compared with the last
// entry: the stored entry is the normalised one, so comparing the raw input
// would let a retry of an unnormalised call add a second entry.
func (s *Service) RecordActual(ctx context.Context, t *model.Task, a tasktier.Actual, reason string) error {
	view, err := s.TaskView(ctx, t)
	if err != nil {
		return err
	}
	if !view.Effective.Applies {
		return errx.Validation("this project has no confirmed repo, so its tasks have no tier")
	}
	if err = normalizeActual(&a, &view); err != nil {
		return err
	}
	if repeatsLast(t.Tier, &a) {
		return nil
	}
	return s.recordWith(ctx, t, a, reason, &view)
}

// normalizeActual puts a into the form that is stored: the state is one of the
// four (empty reads as pending), names are kept only for a complete read, are
// trimmed, unique and sorted, and the version is filled in. A complete read
// classified under the set in force may name only tiers of that set; one made
// under an older set (a.Version differs) cannot be checked against it, and a
// name the set has since lost is shown as "not in the current set" anyway.
func normalizeActual(a *tasktier.Actual, view *tasktier.TaskView) error {
	if a.State == "" {
		a.State = tasktier.StatePending
	}
	if !slices.Contains([]string{tasktier.StatePending, tasktier.StateComplete, tasktier.StateUnavailable, tasktier.StateNotApplicable}, a.State) {
		return errx.Validation(fmt.Sprintf("unknown actual tier state %q", a.State))
	}
	if a.Version == "" {
		a.Version = view.Version
	}
	if a.State != tasktier.StateComplete {
		// Names mean something only for a complete read; keeping them for
		// any other state would let a half-read diff pass as a tier.
		a.Names = nil
		return nil
	}
	names := make([]string, 0, len(a.Names))
	for _, n := range a.Names {
		n = strings.TrimSpace(n)
		if n == "" || slices.Contains(names, n) {
			continue
		}
		if a.Version == view.Version && !slices.Contains(view.Names, n) {
			return errx.Validation(fmt.Sprintf("tier %q is not in the set the diff was classified under", n))
		}
		names = append(names, n)
	}
	slices.Sort(names)
	a.Names = names
	if len(names) == 0 {
		a.Names = nil
	}
	return nil
}

// repeatsLast reports whether a (already normalised) is the very entry the
// history ends with, which is what a retry of the same write produces.
func repeatsLast(v *tasktier.Values, a *tasktier.Actual) bool {
	if v == nil || len(v.History) == 0 {
		return false
	}
	last := v.History[len(v.History)-1]
	return last.Kind == tasktier.KindActual && last.State == a.State && last.Version == a.Version &&
		slices.Equal(last.Names, a.Names) && slices.Equal(last.SHAs, a.SHAs)
}

// recordWith stores an actual stamped with the set of view, the one the
// caller classified under. The hand-over's pending write in gates.go comes
// through here too.
func (s *Service) recordWith(ctx context.Context, t *model.Task, a tasktier.Actual, reason string, view *tasktier.TaskView) error {
	if !view.Effective.Applies {
		return errx.Validation("this project has no confirmed repo, so its tasks have no tier")
	}
	if err := normalizeActual(&a, view); err != nil {
		return err
	}
	a.ComputedAt = utc.Now()
	return s.write(ctx, t, &tasktier.Change{
		Kind: tasktier.KindActual, Names: a.Names, State: a.State, By: tasktier.BySystem, Reason: reason, SHAs: a.SHAs,
	}, &a, view)
}
