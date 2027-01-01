package service

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

// verdicts are the reviews of the tasks.
func (s *Service) verdicts(ctx context.Context, tasks []*taskmodel.Task) ([]release.Verdict, error) {
	if len(tasks) == 0 {
		return nil, nil
	}
	ids, keyOf := make([]bson.ObjectID, 0, len(tasks)), map[bson.ObjectID]string{}
	for _, t := range tasks {
		if keyOf[t.ID] == "" {
			ids, keyOf[t.ID] = append(ids, t.ID), t.Key
		}
	}
	found, err := s.cfg.Verdicts.Verdicts(ctx, ids)
	if err != nil {
		return nil, err
	}
	alone, err := s.cfg.Verdicts.CommitVerdicts(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]release.Verdict, 0, len(found)+len(alone))
	for _, c := range append(found, alone...) {
		out = append(out, release.VerdictOf(keyOf[c.TaskID], c))
	}
	return out, nil
}

// answerElsewhere finds the refused commits whose fix got its ok in another repo. The
// hand-overs of all tasks where that is possible are one query, mostly there is none.
func (s *Service) answerElsewhere(ctx context.Context, f *release.Facts, tasks []*taskmodel.Task) error {
	asked := f.AskedElsewhere()
	if len(asked) == 0 {
		return nil
	}
	var ids []bson.ObjectID
	for _, t := range tasks {
		if slices.Contains(asked, t.Key) {
			ids = append(ids, t.ID)
		}
	}
	reports, err := s.cfg.Verdicts.HandedOver(ctx, ids)
	if err != nil {
		return err
	}
	confirmed, err := s.cfg.Repos(ctx, f.Line.ProjectID)
	if err != nil {
		return err
	}
	of := map[bson.ObjectID][]*taskmodel.Comment{}
	for _, c := range reports {
		of[c.TaskID] = append(of[c.TaskID], c)
	}
	for _, t := range tasks {
		if len(of[t.ID]) > 0 {
			f.AnswerElsewhere(t.Key, of[t.ID], confirmed)
			delete(of, t.ID) // a task can be in the list twice
		}
	}
	return nil
}

// tasksOf are the tasks the commits name, those whose pull request made one, and
// those of the project under which a commit without a task was reviewed.
func (s *Service) tasksOf(ctx context.Context, f *release.Facts) ([]*taskmodel.Task, error) {
	var keys, alone []string
	var since time.Time
	for i := range f.Line.Commits {
		c := &f.Line.Commits[i]
		keys = append(keys, c.Keys...)
		if len(c.Keys) == 0 {
			if alone = append(alone, c.SHA); since.IsZero() || c.At.Before(since) {
				since = c.At
			}
		}
	}
	for _, m := range f.Merges {
		keys = append(keys, m.TaskKey)
	}
	var out []*taskmodel.Task
	var err error
	slices.Sort(keys)
	if keys = slices.Compact(keys); len(keys) > 0 {
		if out, err = s.cfg.Tasks.NamesByKeys(ctx, keys); err != nil {
			return nil, err
		}
	}
	if len(alone) == 0 {
		return out, nil
	}
	// The clock of who committed may be ahead.
	ids, err := s.cfg.Verdicts.ReviewedAt(ctx, alone, since.Add(-24*time.Hour))
	if err != nil || len(ids) == 0 {
		return out, err
	}
	reviewed, err := s.cfg.Tasks.NamesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, t := range reviewed {
		if t.ProjectID == f.Line.ProjectID {
			out = append(out, t)
		}
	}
	return out, nil
}
