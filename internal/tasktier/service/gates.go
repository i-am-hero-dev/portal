package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Applies reports whether the task has a tier at all: its project has a
// confirmed repo. The gates switch does not matter: the actual tier is recorded
// with the switch off too, so it is already there when the owner turns it on.
func (s *Service) Applies(ctx context.Context, t *model.Task) (bool, error) {
	return s.hasRepo(ctx, t)
}

// GatesOn reports whether tier gates apply to the task: the project has a
// confirmed repo and its switch is on. It reads only those two, never the tier
// sets: with the switch off, a failing read of a repo file or of the user's set
// must not stop a merge or a close that has nothing to do with tiers.
func (s *Service) GatesOn(ctx context.Context, t *model.Task) (bool, error) {
	has, err := s.hasRepo(ctx, t)
	if err != nil || !has {
		return false, err
	}
	row, err := s.projectRow(ctx, t.ProjectID)
	if err != nil {
		return false, err
	}
	return row.Gates, nil
}

// GatesOnForProject reads only the project's switch. The Review page asks it
// before resolving any task, so a user with no project gated pays one cheap
// read per project instead of a full tier resolve of every open task.
func (s *Service) GatesOnForProject(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	row, err := s.projectRow(ctx, projectID)
	if err != nil {
		return false, err
	}
	return row.Gates, nil
}

// CloseNeedsPerson says whether only a person may close the task, with the
// project's gates on. That is so when the effective tier is known and asks for
// a person, and also while a hand-over's diff has not been judged yet or could
// not be read (names is then empty): an agent must not close a task faster than
// its tier is known. The owner's own tier value is a decision and counts as
// known. A task never handed over is not locked by an unknown tier.
func (s *Service) CloseNeedsPerson(ctx context.Context, t *model.Task) (names []string, needed bool, err error) {
	on, err := s.GatesOn(ctx, t)
	if err != nil || !on {
		return nil, false, err
	}
	_, v, err := s.snapshot(ctx, t)
	if err != nil {
		return nil, false, err
	}
	e := &v.Effective
	switch {
	case e.Known && e.Flags.PersonCheck:
		return e.Names, true, nil
	case !e.Known && e.From != tasktier.FromOwner && t.Tier != nil && t.Tier.Actual.WaitsForRead():
		return nil, true, nil
	}
	return nil, false, nil
}

// JudgeMerge records the actual tier of the task's diff and says whether the
// tier gate holds an auto-merge. It is called by auto-merge with the diff it
// read for the current head; it does nothing (GatesOn false) when the
// project's switch is off, so the merge then behaves exactly as before.
//
// The merge is held unless the diff was read in full and the effective tier
// is known and allows it: automerge on, no split. A task without a tier is
// held. Several actual tiers combine strictly (see Resolve). The rules are read
// once: the paths are sorted, the result recorded and the flags applied all
// under the same set and version.
func (s *Service) JudgeMerge(ctx context.Context, t *model.Task, d tasktier.Diff) (tasktier.Verdict, error) {
	on, err := s.GatesOn(ctx, t)
	if err != nil || !on {
		return tasktier.Verdict{}, err
	}
	active, view, err := s.snapshot(ctx, t)
	if err != nil {
		return tasktier.Verdict{}, err
	}
	actual, cls, why := classifyWith(active, d)
	if err = s.recordIfChanged(ctx, t, actual, "read before an auto-merge", &view); err != nil {
		return tasktier.Verdict{}, err
	}
	if actual.State != tasktier.StateComplete {
		return tasktier.Verdict{GatesOn: true, Hold: tasktier.HoldPrefix + ": the actual tier is " + strings.ReplaceAll(actual.State, "_", " ") + explain(why)}, nil
	}
	vals := tasktier.Values{}
	if t.Tier != nil {
		vals = *t.Tier
	}
	vals.Actual = actual
	eff := tasktier.Resolve(&vals, active.Set, true)
	return tasktier.Verdict{GatesOn: true, Hold: holdReason(&eff, &cls)}, nil
}

func explain(why string) string {
	if why == "" {
		return ""
	}
	return " (" + why + ")"
}

// holdReason is why the effective tier does not allow a merge, "" when it does.
func holdReason(e *tasktier.Effective, cls *tasktier.Classification) string {
	names := strings.Join(e.Names, ", ")
	switch {
	case len(e.NotInSet) > 0:
		return tasktier.HoldPrefix + ": tier " + strings.Join(e.NotInSet, ", ") + " is not in the current set, which counts as no tier"
	case !e.Known:
		return tasktier.HoldPrefix + ": the task has no tier (nothing predicted and the diff matches no tier's paths); set one on the task page"
	case e.Flags.Split:
		return tasktier.HoldPrefix + ": tier " + names + " must be split into subtasks" + hitList(e, cls)
	case !e.Flags.Automerge:
		return tasktier.HoldPrefix + ": tier " + names + " does not allow auto-merge" + hitList(e, cls)
	}
	return ""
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

// classifyWith turns a diff into an Actual under the set already read. why
// says what made it unavailable. A set that is not in force (a repo file that
// was never valid) or is empty cannot sort anything, so it never gives a
// "complete, nothing special" answer.
func classifyWith(active *tasktier.Active, d tasktier.Diff) (a tasktier.Actual, cls tasktier.Classification, why string) {
	a = tasktier.Actual{SHAs: slices.Clone(d.SHAs)}
	switch {
	case d.Unavailable != "":
		a.State = tasktier.StateUnavailable
		return a, cls, d.Unavailable
	case d.NoCode:
		a.State = tasktier.StateNotApplicable
		return a, cls, ""
	case active.Source == tasktier.SourceUnavailable || len(active.Set) == 0:
		a.State = tasktier.StateUnavailable
		return a, cls, "no valid tier set is in force"
	}
	cls = tasktier.Classify(d.Files, active.Set)
	a.State, a.Names = tasktier.StateComplete, cls.Names
	return a, cls, ""
}

// RecordDiff completes the pending actual of hand-over gen with what the diff
// says, once: it reports false, writing nothing, when the actual is no longer
// that pending one (the read ran twice, or a newer hand-over replaced it).
func (s *Service) RecordDiff(ctx context.Context, t *model.Task, gen string, d tasktier.Diff, reason string) (bool, error) {
	if s.tasks == nil {
		return false, errors.New("tasktier service: no task storage")
	}
	active, view, err := s.snapshot(ctx, t)
	if err != nil || !view.Effective.Applies {
		return false, err
	}
	a, _, _ := classifyWith(active, d)
	a.Version, a.ComputedAt = view.Version, utc.Now()
	ch := &tasktier.Change{
		Kind: tasktier.KindActual, Names: a.Names, State: a.State, By: tasktier.BySystem, Reason: reason, SHAs: a.SHAs,
		At: a.ComputedAt, Source: view.Source, Version: view.Version,
	}
	ok, err := s.tasks.ApplyActualOnce(ctx, t.ID, gen, ch, &a)
	if err != nil || !ok {
		return false, err
	}
	if t.Tier == nil {
		t.Tier = &tasktier.Values{}
	}
	a.Gen = gen
	t.Tier.Actual = a
	t.Tier.History = append(t.Tier.History, *ch)
	return true, nil
}

// recordIfChanged records the actual unless the task already holds the same
// state, names, shas and set version: repeated check runs of one head must
// not fill the history with identical lines.
func (s *Service) recordIfChanged(ctx context.Context, t *model.Task, a tasktier.Actual, reason string, view *tasktier.TaskView) error {
	if t.Tier != nil {
		cur := t.Tier.Actual
		if cur.State == a.State && cur.Version == view.Version && slices.Equal(cur.Names, a.Names) && slices.Equal(cur.SHAs, a.SHAs) {
			return nil
		}
	}
	return s.recordFree(ctx, t, &a, reason, view)
}

// recordFree stores the actual of a pre-merge judgement unless a hand-over
// already owns the task's actual (pending, or read): the hand-over's read has
// the whole diff, linked commits included, and a judgement of one PR must not
// replace it nor undo its pending mark.
func (s *Service) recordFree(ctx context.Context, t *model.Task, a *tasktier.Actual, reason string, view *tasktier.TaskView) error {
	if t.Tier != nil && t.Tier.Actual.Gen != "" {
		return nil
	}
	a.Version, a.ComputedAt = view.Version, utc.Now()
	ch := &tasktier.Change{
		Kind: tasktier.KindActual, Names: a.Names, State: a.State, By: tasktier.BySystem, Reason: reason, SHAs: a.SHAs,
		At: a.ComputedAt, Source: view.Source, Version: view.Version,
	}
	ok, err := s.tasks.ApplyActualFree(ctx, t.ID, ch, a)
	if err != nil || !ok {
		return err
	}
	if t.Tier == nil {
		t.Tier = &tasktier.Values{}
	}
	t.Tier.Actual = *a
	t.Tier.History = append(t.Tier.History, *ch)
	return nil
}

// RefuseClose is the error a non-person gets when closing a task whose tier
// asks for a person, or is not known yet.
func RefuseClose(names []string) error {
	if len(names) == 0 {
		return errx.Forbidden("the tier of this task is not known yet (its diff is being read or could not be read): a person closes it; an agent moves it to review")
	}
	return errx.Forbidden("tier " + strings.Join(names, ", ") + " needs a person to close this task: close it yourself in the browser or with a user token; an agent moves it to review")
}
