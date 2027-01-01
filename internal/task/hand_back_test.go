package task_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// openAt is the last commit of the one open pull request of any task.
type openAt string

func (o openAt) OpenHeads(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]model.PullHeads, error) {
	return map[bson.ObjectID]model.PullHeads{ids[0]: {Last: []string{string(o)}}}, nil
}

func TestCheckHandBack(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	back := &model.Comment{ID: bson.NewObjectID(), Review: &model.Review{Verdict: model.ReviewBack, SHA: "aaaaaaa1"}}
	for name, c := range map[string]struct {
		owner    bool
		imported bool
		heads    openAt
		edits    []*model.DescriptionChange
		next     *model.Report
		refused  bool
	}{
		"the backed head":                       {refused: true},
		"an imported ok after the back":         {imported: true, refused: true},
		"the owner, the pull request at it":     {owner: true, heads: "aaaaaaa1", refused: true},
		"the owner, no open pull request":       {owner: true},
		"nothing to commit, no pull request":    {next: &model.Report{NoCode: true}},
		"the text of the task changed after it": {edits: []*model.DescriptionChange{{Previous: "do a and b", Current: "do a"}}},
	} {
		comments := taskmocks.NewCommentService(t)
		said := []*model.Comment{back}
		if c.imported {
			ok := &model.Review{Verdict: model.ReviewOK, SHA: "ccccccc3"}
			said = append(said, &model.Comment{CreatedAt: back.CreatedAt.Add(1), MergedFrom: "DEMO-9", Review: ok})
		}
		comments.EXPECT().ListByTask(mock.Anything, tk.ID.Hex()).Return(said, nil).Once()
		for _, e := range c.edits {
			e.ChangedAt = back.CreatedAt.Add(1)
		}
		gate := &task.BackGate{Comments: comments, History: func(context.Context, string) ([]*model.DescriptionChange, error) { return c.edits, nil }}
		if c.heads != "" {
			gate.Heads = c.heads
		}
		ctx := actor.Set(t.Context(), actor.Actor{ID: "bot", Type: actor.TypeAgent})
		if c.owner {
			ctx = actor.Set(t.Context(), actor.Actor{ID: "alice", Type: actor.TypeUser})
		}
		err := gate.CheckHandBack(tenant.Set(ctx, "u1"), tk, c.next)
		if !c.refused {
			require.NoError(t, err, name)
			continue
		}
		assert.ErrorContains(t, err, "the back of aaaaaaa1 is not fixed: push the fix first", name)
	}
}
