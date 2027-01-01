package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

var _ task.Standings = (*CommentServiceImpl)(nil)

type standingReader interface {
	FindStandingFields(ctx context.Context, ids []bson.ObjectID) ([]*model.Task, error)
}

// Standings implements task.Standings: the tasks, their verdicts and reports, the
// delivery records.
func (s *CommentServiceImpl) Standings(ctx context.Context, tasks []*model.Task) (map[bson.ObjectID]*task.Standing, error) {
	if len(tasks) == 0 {
		return nil, nil
	}
	comments, okC := s.storage.(task.ReviewVerdicts)
	store, okT := s.taskStorage.(standingReader)
	if !okC || !okT {
		return nil, errors.New("this storage cannot say how far tasks have got")
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	found, err := store.FindStandingFields(ctx, ids)
	if err != nil {
		return nil, err
	}
	said, err := comments.FindReviewVerdicts(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[bson.ObjectID]*task.Standing, len(found))
	for _, t := range found {
		out[t.ID] = &task.Standing{OpenQuestions: t.OpenQuestions(), Unanswered: t.UnansweredByHand(), ChangedAt: t.UpdatedAt}
	}
	byTask := map[bson.ObjectID][]*model.Comment{}
	for _, c := range said { // the oldest first
		byTask[c.TaskID] = append(byTask[c.TaskID], c)
	}
	for id, st := range out {
		list := byTask[id]
		if n := len(list); n > 0 && list[n-1].CreatedAt.After(st.ChangedAt) {
			st.ChangedAt = list[n-1].CreatedAt
		}
		last, sha, unreviewed := model.LastVerdict(list)
		if last != nil {
			st.Verdict, st.VerdictAt, st.SHA, st.Unreviewed = last.Review.Verdict, last.CreatedAt, sha, unreviewed
		}
	}
	return out, s.addLive(ctx, out)
}

func (s *CommentServiceImpl) addLive(ctx context.Context, all map[bson.ObjectID]*task.Standing) error {
	ask := map[bson.ObjectID][]string{}
	for id, st := range all {
		if st.SHA != "" {
			ask[id] = []string{st.SHA}
		}
	}
	if s.commits == nil || len(ask) == 0 {
		return nil
	}
	live, err := s.commits.CommitsLive(ctx, ask)
	if err != nil {
		return err
	}
	for id, shas := range ask {
		if on, known := live[id][shas[0]]; known {
			all[id].Live = &on
		}
	}
	return nil
}
