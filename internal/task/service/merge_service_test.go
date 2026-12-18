package service_test

import (
	"context"
	"testing"

	"iamhero.dev/pkg/errx"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
)

// noteRecorder is a task.CommentService that records typed comments.
type noteRecorder struct {
	task.CommentService
	bodies []string
	types  []string
	moves  []string
}

// MoveToTask records the move and reports two comments moved.
func (n *noteRecorder) MoveToTask(_ context.Context, from, to, key string) (int64, error) {
	n.moves = append(n.moves, from+">"+to+":"+key)
	return 2, nil
}

func (n *noteRecorder) CreateTyped(_ context.Context, _, body, typ string) (*model.Comment, error) {
	n.bodies = append(n.bodies, body)
	n.types = append(n.types, typ)
	return &model.Comment{}, nil
}

func TestMergeService_Merge(t *testing.T) {
	target := &model.Task{ID: bson.NewObjectID(), Key: "HERO-1", Description: "main"}
	dup := &model.Task{
		ID: bson.NewObjectID(), Key: "HERO-2", Title: "dup", Description: "extra detail",
		Tags: []model.TagPair{{Key: "home"}},
	}
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, target.ID.Hex()).Return(target, nil)
	tasks.EXPECT().GetByID(mock.Anything, dup.ID.Hex()).Return(dup, nil)
	tasks.EXPECT().ListSubtasks(mock.Anything, dup.ID.Hex()).Return(nil, nil)
	tasks.EXPECT().Update(mock.Anything, target.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return in.Description != nil && *in.Description == "main\n\n---\nMerged from HERO-2 (dup):\n\nextra detail"
	})).Return(target, nil)
	tasks.EXPECT().SetTag(mock.Anything, target.ID.Hex(), "home", "").Return(target, nil)
	tasks.EXPECT().SetTag(mock.Anything, dup.ID.Hex(), "merged-into", "HERO-1").Return(dup, nil)
	tasks.EXPECT().Delete(mock.Anything, dup.ID.Hex()).Return(nil)
	notes := &noteRecorder{}

	m, err := service.NewMergeService(tasks, notes, zap.NewNop())
	require.NoError(t, err)
	_, err = m.Merge(context.Background(), target.ID.Hex(), []string{dup.ID.Hex()})
	require.NoError(t, err)
	assert.Equal(t, []string{"Merged HERO-2 into this task. Moved 2 comment(s) here."}, notes.bodies)
	assert.Equal(t, []string{dup.ID.Hex() + ">" + target.ID.Hex() + ":HERO-2"}, notes.moves)
	assert.Equal(t, []string{model.CommentSystem}, notes.types)
}

func TestMergeService_Refusals(t *testing.T) {
	target := &model.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	parent := &model.Task{ID: bson.NewObjectID(), Key: "HERO-5"}
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, target.ID.Hex()).Return(target, nil)
	tasks.EXPECT().GetByID(mock.Anything, parent.ID.Hex()).Return(parent, nil)
	tasks.EXPECT().ListSubtasks(mock.Anything, parent.ID.Hex()).Return([]*model.Task{{Key: "HERO-6"}}, nil)
	m, err := service.NewMergeService(tasks, &noteRecorder{}, zap.NewNop())
	require.NoError(t, err)

	_, err = m.Merge(context.Background(), target.ID.Hex(), nil)
	require.Error(t, err, "no sources")
	_, err = m.Merge(context.Background(), target.ID.Hex(), []string{target.ID.Hex()})
	require.Error(t, err, "into itself")
	_, err = m.Merge(context.Background(), target.ID.Hex(), []string{parent.ID.Hex()})
	require.ErrorContains(t, err, "has subtasks")
}

func TestMergeService_ForeignRepoTagIsSkippedAndNamed(t *testing.T) {
	target := &model.Task{ID: bson.NewObjectID(), Key: "B-1"}
	src := &model.Task{ID: bson.NewObjectID(), Key: "A-7", Tags: []model.TagPair{{Key: "repo", Value: "a/x"}, {Key: "home"}}}
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, target.ID.Hex()).Return(target, nil)
	tasks.EXPECT().GetByID(mock.Anything, src.ID.Hex()).Return(src, nil)
	tasks.EXPECT().ListSubtasks(mock.Anything, src.ID.Hex()).Return(nil, nil)
	tasks.EXPECT().SetTag(mock.Anything, target.ID.Hex(), "repo", "a/x").Return(nil, errx.Validation("repo:a/x is not a repo of this project"))
	tasks.EXPECT().SetTag(mock.Anything, target.ID.Hex(), "home", "").Return(target, nil)
	tasks.EXPECT().SetTag(mock.Anything, src.ID.Hex(), "merged-into", "B-1").Return(src, nil)
	tasks.EXPECT().Delete(mock.Anything, src.ID.Hex()).Return(nil)
	notes := &noteRecorder{}
	m, err := service.NewMergeService(tasks, notes, zap.NewNop())
	require.NoError(t, err)
	_, err = m.Merge(context.Background(), target.ID.Hex(), []string{src.ID.Hex()})
	require.NoError(t, err, "the merge completes")
	require.Len(t, notes.bodies, 1)
	assert.Contains(t, notes.bodies[0], "Tags not copied: repo:a/x (repo:a/x is not a repo of this project).")
}
