package service

import (
	"context"
	"maps"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// waitFacts is what the reasons of a set of tasks are worked out from.
type waitFacts struct {
	tasks []*model.Task
	// okAt has an entry for a task whose newest verdict is ok: the commit it is about.
	okAt map[bson.ObjectID]string
	// backs is what tasks in progress wait for because a back says so.
	backs map[bson.ObjectID]*model.HeldReason
	open  map[bson.ObjectID]string // the open tasks they wait for, by id
	// pulls are the pull requests of the reviewed ones that are not merged.
	pulls map[bson.ObjectID][]task.OpenPull
}

func (f *waitFacts) openKey(id bson.ObjectID) string { return f.open[id] }

func (f *waitFacts) reviewWait(t *model.Task) *model.ReviewWait {
	if _, ok := f.okAt[t.ID]; !ok {
		return nil
	}
	var deps []string
	for _, id := range t.DependsOn {
		if key := f.open[id]; key != "" {
			deps = append(deps, key)
		}
	}
	return model.NewReviewWait(t, deps, task.PullNames(f.pulls[t.ID]))
}

// readWaits reads the facts in at most four queries. The last two
// are scoped to what the caller may see: a dependency out of
// sight does not hold a task back anywhere else either (see OpenDependencies).
func (s *CommentServiceImpl) readWaits(ctx context.Context, tasks []*model.Task) (*waitFacts, error) {
	comments, okC := s.storage.(task.ReviewVerdicts)
	store, okT := s.taskStorage.(task.WaitReader)
	if !okC || !okT {
		return nil, nil
	}
	var inReview, rest []bson.ObjectID
	inWork := map[bson.ObjectID]*model.Task{}
	for _, t := range tasks {
		switch {
		case t.WorkStatus() == model.StatusReview:
			inReview = append(inReview, t.ID)
		case t.MayWaitForBack():
			inWork[t.ID] = t
		case t.CanBeHeld():
			rest = append(rest, t.ID)
		}
	}
	f := &waitFacts{okAt: map[bson.ObjectID]string{}, backs: map[bson.ObjectID]*model.HeldReason{}}
	byTask, now := map[bson.ObjectID][]*model.Comment{}, utc.Now()
	if judged := slices.AppendSeq(slices.Clone(inReview), maps.Keys(inWork)); len(judged) > 0 {
		var found []*model.Comment
		g, gctx := errgroup.WithContext(ctx) // two reads that do not need each other
		g.Go(func() (err error) {
			found, err = comments.FindReviewVerdicts(gctx, judged)
			return err
		})
		if s.commits != nil && len(inReview) > 0 {
			g.Go(func() (err error) {
				f.pulls, err = s.commits.OpenPulls(gctx, inReview)
				return err
			})
		}
		if err := g.Wait(); err != nil {
			return nil, err
		}
		for _, c := range found {
			byTask[c.TaskID] = append(byTask[c.TaskID], c)
		}
		for id, t := range inWork {
			if w := t.BackWaits(byTask[id], now); w != nil {
				f.backs[id] = w
			} else {
				rest = append(rest, id)
			}
		}
		for _, id := range inReview {
			if model.OKStandsOn(byTask[id], ownHeads(f.pulls[id])) {
				f.okAt[id] = model.ReviewedCommit(byTask[id])
			} else {
				rest = append(rest, id)
			}
		}
	}
	reviewed := slices.Collect(maps.Keys(f.okAt))
	wait := slices.AppendSeq(reviewed, maps.Keys(f.backs))
	if len(wait)+len(rest) == 0 {
		return nil, nil
	}
	var err error
	if f.tasks, err = store.FindWaitFields(ctx, wait, rest); err != nil {
		return nil, err
	}
	// The rows of a list come without a status history, which can tell that the wait is over.
	for _, t := range f.tasks {
		if f.backs[t.ID] != nil {
			f.backs[t.ID] = t.BackWaits(byTask[t.ID], now)
		}
	}
	f.open, err = openTasks(ctx, store, f.tasks)
	return f, err
}

// ownHeads are the commits that an ok has to be about.
func ownHeads(pulls []task.OpenPull) []string {
	var out []string
	for i := range pulls {
		if pulls[i].Own {
			out = append(out, pulls[i].Head)
		}
	}
	return out
}

// openTasks are the keys of the tasks that tasks depend on, or were put on
// hold for, and that are not closed yet, read in one query.
func openTasks(ctx context.Context, store task.WaitReader, tasks []*model.Task) (map[bson.ObjectID]string, error) {
	var ids []bson.ObjectID
	for _, t := range tasks {
		ids = append(ids, t.DependsOn...)
		if t.HeldBy != nil && t.HeldBy.Kind == model.HeldTask {
			ids = append(ids, t.HeldBy.TaskID)
		}
	}
	deps, err := store.FindTaskStates(ctx, nil, ids) // no ids: no query
	if err != nil {
		return nil, err
	}
	open := map[bson.ObjectID]string{}
	for _, d := range deps {
		if !model.IsClosed(d.Status) {
			open[d.ID] = d.Key
		}
	}
	return open, nil
}
