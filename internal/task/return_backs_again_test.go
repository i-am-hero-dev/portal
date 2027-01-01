package task_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// headsInTurn answers its reads in order, "" being a pull request that was closed and "-" a
// failed read; the last answer stays.
type headsInTurn []string

func (h *headsInTurn) OpenHeads(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]model.PullHeads, error) {
	next := (*h)[0]
	if len(*h) > 1 {
		*h = (*h)[1:]
	}
	switch next {
	case "-":
		return nil, errors.New("503")
	case "":
		return map[bson.ObjectID]model.PullHeads{}, nil
	}
	return map[bson.ObjectID]model.PullHeads{ids[0]: {Last: []string{next}}}, nil
}

// A fix that is stored while the task is being sent back is never lost, also when GitHub
// fails then: the next sweep looks again.
func TestReturnBacks_ReadsAgain(t *testing.T) {
	const backed, fix = "aaaaaaa1", "bbbbbbb2"
	backAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	back := &model.Comment{ID: bson.NewObjectID(), CreatedAt: backAt, Review: &model.Review{Verdict: model.ReviewBack, SHA: backed}}
	report := &model.Comment{CreatedAt: backAt.Add(2 * time.Minute), Report: &model.Report{State: model.ReportReadyForReview, Commits: []model.CommitRef{{SHA: fix}}}}
	closed := &model.Comment{CreatedAt: backAt.Add(2 * time.Minute), Report: &model.Report{State: model.ReportReadyForReview, NoCode: true}}
	sent, restored := model.StatusInProgress, model.StatusReview
	for name, c := range map[string]struct {
		heads   headsInTurn
		later   *model.Comment // stored after the first read of the comments
		refused bool           // the first write finds the task changed
		fails   bool           // the first sweep reports an error
		moves   []string
	}{
		"fixed before a write retry":          {heads: headsInTurn{backed, fix}, later: report, refused: true},
		"closed before a write retry":         {heads: headsInTurn{backed, ""}, later: closed, refused: true},
		"fixed before the move is checked":    {heads: headsInTurn{backed, fix}, later: report, moves: []string{sent, restored}},
		"closed before the move is checked":   {heads: headsInTurn{backed, ""}, later: closed, moves: []string{sent, restored}},
		"fixed, and GitHub fails then":        {heads: headsInTurn{backed, "-", fix}, later: report, fails: true, moves: []string{sent, restored}},
		"closed, and GitHub fails then":       {heads: headsInTurn{backed, "-", ""}, later: closed, fails: true, moves: []string{sent, restored}},
		"pushed again, not handed over":       {heads: headsInTurn{backed, fix}, moves: []string{sent}},
		"nothing claims a fix, GitHub unread": {heads: headsInTurn{backed, "-"}, moves: []string{sent}},
	} {
		moved := func(to, by string) *model.Task {
			return &model.Task{TenantID: "u1", Status: to, StatusHistory: []model.StatusChange{
				{To: to, ActorType: "agent", ChangedBy: by, ChangedAt: backAt.Add(time.Minute), SentBackAt: backed},
			}}
		}
		was, is := moved(model.StatusReview, "tok"), moved(model.StatusInProgress, task.ReturnActorID)
		tasks, comments := taskmocks.NewService(t), taskmocks.NewCommentService(t)
		now, said, refuse := was, []*model.Comment{back}, c.refused
		tasks.EXPECT().GetByID(mock.Anything, was.ID.Hex()).RunAndReturn(func(context.Context, string) (*model.Task, error) { return now, nil })
		comments.EXPECT().ListByTask(mock.Anything, was.ID.Hex()).RunAndReturn(func(context.Context, string) ([]*model.Comment, error) {
			got := said
			if c.later != nil {
				said = []*model.Comment{back, c.later}
			}
			return got, nil
		})
		var moves []string
		tasks.EXPECT().Update(mock.Anything, was.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in *task.UpdateInput) (*model.Task, error) {
			if refuse {
				refuse = false
				return nil, task.ErrTaskChanged
			}
			moves = append(moves, *in.Status)
			now = was
			if *in.Status == sent {
				now = is
			}
			return now, nil
		}).Maybe()
		heads := c.heads
		// The lists are what the status says, as in the database.
		in := func(status string) func(context.Context) ([]*model.Task, error) {
			return func(context.Context) ([]*model.Task, error) {
				if now.Status != status {
					return nil, nil
				}
				return []*model.Task{now}, nil
			}
		}
		r := &task.ReturnBacks{InReview: in(model.StatusReview), Returned: in(model.StatusInProgress), Tasks: tasks,
			Gate: task.BackGate{Comments: comments, Heads: &heads, History: func(context.Context, string) ([]*model.DescriptionChange, error) {
				return nil, nil
			}},
		}

		require.Equal(t, c.fails, r.Run(t.Context()) != nil, name)
		if c.fails {
			require.NoError(t, r.Run(t.Context()), name)
		}

		assert.Equal(t, c.moves, moves, name)
	}
}

// A report that comes after the move is judged by its own hand-over, and a task that was
// restored is judged again.
func TestReturnBacks_LaterRounds(t *testing.T) {
	const backed, fix = "aaaaaaa1", "bbbbbbb2"
	backAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	back := &model.Comment{ID: bson.NewObjectID(), CreatedAt: backAt, Review: &model.Review{Verdict: model.ReviewBack, SHA: backed}}
	report := func(at time.Duration) *model.Comment {
		return &model.Comment{CreatedAt: backAt.Add(at), Report: &model.Report{State: model.ReportReadyForReview, Commits: []model.CommitRef{{SHA: fix}}}}
	}
	handed := model.StatusChange{To: model.StatusReview, ActorType: "agent", ChangedAt: backAt.Add(time.Minute)}
	sent := model.StatusChange{To: model.StatusInProgress, ChangedBy: task.ReturnActorID, SentBackAt: backed, ChangedAt: backAt.Add(time.Hour)}
	restored := model.StatusChange{To: model.StatusReview, ChangedBy: task.ReturnActorID, Auto: true, ChangedAt: backAt.Add(2 * time.Hour)}
	for name, c := range map[string]struct {
		history []model.StatusChange
		report  *model.Comment
		head    string
		moves   []string
	}{
		"a later report whose move was refused": {history: []model.StatusChange{handed, sent}, report: report(3 * time.Hour), head: fix},
		"restored, then reset to the back":      {history: []model.StatusChange{handed, sent, restored}, report: report(time.Minute), head: backed, moves: []string{model.StatusInProgress}},
		"restored, still fixed":                 {history: []model.StatusChange{handed, sent, restored}, report: report(time.Minute), head: fix},
	} {
		now := &model.Task{TenantID: "u1", Status: c.history[len(c.history)-1].To, StatusHistory: c.history}
		tasks, comments := taskmocks.NewService(t), taskmocks.NewCommentService(t)
		tasks.EXPECT().GetByID(mock.Anything, now.ID.Hex()).Return(now, nil)
		comments.EXPECT().ListByTask(mock.Anything, now.ID.Hex()).Return([]*model.Comment{back, c.report}, nil)
		var moves []string
		tasks.EXPECT().Update(mock.Anything, now.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in *task.UpdateInput) (*model.Task, error) {
			moves = append(moves, *in.Status)
			return &model.Task{}, nil
		}).Maybe()
		list := func(status string) func(context.Context) ([]*model.Task, error) {
			return func(context.Context) ([]*model.Task, error) {
				if now.Status != status {
					return nil, nil
				}
				return []*model.Task{now}, nil
			}
		}
		// After a move the fake task stays as it was: one sweep is enough.
		r := &task.ReturnBacks{InReview: list(model.StatusReview), Returned: list(model.StatusInProgress), Tasks: tasks,
			Gate: task.BackGate{Comments: comments, Heads: &headsInTurn{c.head}, History: func(context.Context, string) ([]*model.DescriptionChange, error) {
				return nil, nil
			}},
		}

		require.NoError(t, r.Run(t.Context()), name)

		if c.moves == nil {
			assert.Empty(t, moves, name)
			continue
		}
		assert.Equal(t, c.moves[0], moves[0], name)
	}
}
