package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// hasRepo: only tasks of projects with a repo have a tier. The repo itself is
// resolved by tags.EffectiveRepo (through the ProjectRepos adapter), not here.
func (s *Service) hasRepo(ctx context.Context, t *model.Task) (bool, error) {
	repo, err := s.projectRepo(ctx, t.ProjectID)
	if err != nil {
		return false, fmt.Errorf("project repo: %w", err)
	}
	return repo != "", nil
}

// TaskView resolves the tier of t. It is the one entry point for the task
// page, get_task, list filters and auto-merge, so all of them read the same
// effective tier.
func (s *Service) TaskView(ctx context.Context, t *model.Task) (tasktier.TaskView, error) {
	views, err := s.TaskViews(ctx, []*model.Task{t})
	if err != nil {
		return tasktier.TaskView{}, err
	}
	return views[0], nil
}

// TaskViews resolves many tasks at once, asking for each project's set and
// repo only once: a list of hundreds of tasks costs one lookup per project.
// The result is in the order of tasks.
func (s *Service) TaskViews(ctx context.Context, tasks []*model.Task) ([]tasktier.TaskView, error) {
	type perProject struct {
		active  tasktier.Active
		hasRepo bool
	}
	cache := map[bson.ObjectID]perProject{}
	ids := make([]bson.ObjectID, 0, len(tasks))
	for _, t := range tasks {
		ids = append(ids, t.ProjectID)
	}
	if err := s.Prime(ctx, ids); err != nil {
		return nil, err
	}
	out := make([]tasktier.TaskView, 0, len(tasks))
	for _, t := range tasks {
		p, ok := cache[t.ProjectID]
		if !ok {
			active, err := s.Active(ctx, t.ProjectID)
			if err != nil {
				return nil, err
			}
			repo, err := s.hasRepo(ctx, t)
			if err != nil {
				return nil, err
			}
			p = perProject{active: active, hasRepo: repo}
			cache[t.ProjectID] = p
		}
		out = append(out, viewFor(t, &p.active, p.hasRepo))
	}
	return out, nil
}

// viewFor resolves one task under a set already read. Callers that decide
// something from the view (a merge, a close) read the set once and pass it
// here, so the paths, the flags and the recorded version all come from the
// same rules.
func viewFor(t *model.Task, active *tasktier.Active, hasRepo bool) tasktier.TaskView {
	v := tasktier.Values{}
	if t.Tier != nil {
		v = *t.Tier
	}
	eff := tasktier.Resolve(t.Tier, active.Set, hasRepo)
	if active.Reading {
		eff.NotInSet = nil // there is no set yet to miss a name in
	}
	var unreviewed []string
	if h := t.FirstHandOut; h != nil && h.Skipped != nil {
		unreviewed = tasktier.NeededReview(&v.Actual, active.Set)
	}
	return tasktier.TaskView{
		Unreviewed: unreviewed,
		Values:     v, Effective: eff, Reading: active.Reading, Behind: gatesWait(t, active, hasRepo),
		Source: active.Label(), Version: active.Version, Names: active.Set.Names(), Gates: active.Gates,
	}
}

// gatesWait: the gates of an open task wait for a push to be read. A first read
// (Reading) is a state of its own.
func gatesWait(t *model.Task, active *tasktier.Active, hasRepo bool) bool {
	return active.Behind && !active.Reading && active.Gates && hasRepo && !model.IsClosed(t.Status)
}

// snapshot reads the rules once and resolves the task under them.
func (s *Service) snapshot(ctx context.Context, t *model.Task) (*tasktier.Active, tasktier.TaskView, error) {
	active, err := s.Active(ctx, t.ProjectID)
	if err != nil {
		return nil, tasktier.TaskView{}, err
	}
	repo, err := s.hasRepo(ctx, t)
	if err != nil {
		return nil, tasktier.TaskView{}, err
	}
	return &active, viewFor(t, &active, repo), nil
}

// SetOwner sets the owner's tier of t to name, or clears it when name is
// empty. Only a person may: an agent or the system gets 403, so an agent can
// never relax the rules it is judged by. name must be in the set in force; a
// tier below the actual one is allowed, it is the owner's decision.
func (s *Service) SetOwner(ctx context.Context, t *model.Task, name, reason string) error {
	// Explicit, not FromContext: a context with no actor must not pass as the
	// owner. The session middleware sets the user actor; anything else is 403.
	who, ok := actor.Explicit(ctx)
	if !ok || who.Type != actor.TypeUser {
		return errx.Forbidden("only the owner can set a task tier")
	}
	name = strings.TrimSpace(name)
	view, err := s.TaskView(ctx, t)
	if err != nil {
		return err
	}
	if !view.Effective.Applies {
		return errx.Validation("this project has no confirmed repo, so its tasks have no tier")
	}
	if name != "" && view.Reading {
		return errx.Conflict("the repo's tier file is being read for the first time: try again in a minute")
	}
	if name != "" && !slices.Contains(view.Names, name) {
		return errx.Validation(fmt.Sprintf("tier %q is not in the set in force; allowed: %s", name, strings.Join(view.Names, ", ")))
	}
	if view.Values.Owner == name {
		return nil
	}
	return s.write(ctx, t, &tasktier.Change{
		Kind: tasktier.KindOwner, Names: nonEmpty(name), By: tasktier.ByUser, ByName: who.Name, Reason: reason,
	}, nil, &view)
}

// write stamps the change with the time and the set in force, stores it and
// mirrors it on t so the caller sees the new values.
func (s *Service) write(ctx context.Context, t *model.Task, ch *tasktier.Change, a *tasktier.Actual, view *tasktier.TaskView) error {
	if s.tasks == nil {
		return errors.New("tasktier service: no task storage")
	}
	ch.At, ch.Source, ch.Version = utc.Now(), view.Source, view.Version
	if a != nil && a.Version != "" {
		// An actual keeps the version its names were computed under.
		ch.Version = a.Version
	}
	if err := s.tasks.ApplyTier(ctx, t.ID, ch, a); err != nil {
		return fmt.Errorf("write task tier: %w", err)
	}
	if t.Tier == nil {
		t.Tier = &tasktier.Values{}
	}
	switch ch.Kind {
	case tasktier.KindOwner:
		t.Tier.Owner = first(ch.Names)
	case tasktier.KindPredicted:
		t.Tier.Predicted = first(ch.Names)
	case tasktier.KindActual:
		t.Tier.Actual = *a
	}
	t.Tier.History = append(t.Tier.History, *ch)
	s.told(ctx, t.ID)
	return nil
}

func first(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func nonEmpty(name string) []string {
	if name == "" {
		return nil
	}
	return []string{name}
}
