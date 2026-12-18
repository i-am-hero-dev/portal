package inbox

import (
	"context"
	"strings"
	"testing"

	"iamhero.dev/pkg/errx"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	thoughtmodel "iamhero.dev/internal/thought/model"
)

func TestSplitContent(t *testing.T) {
	title, desc := splitContent("  Call the plumber\nabout the leak\nunder the sink ")
	assert.Equal(t, "Call the plumber", title)
	assert.Equal(t, "about the leak\nunder the sink", desc)

	long := strings.Repeat("я", 250)
	title, desc = splitContent(long)
	assert.Len(t, []rune(title), 200)
	assert.Equal(t, long, desc, "full text kept when the title is cut")
}

func TestProcess(t *testing.T) {
	item := &thoughtmodel.Thought{ID: bson.NewObjectID(), Content: "Buy paint\nwhite, 5l", Status: thoughtmodel.StatusRaw}
	created := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HOME-3"}
	thoughts := thoughtmocks.NewService(t)
	tasks := taskmocks.NewService(t)
	thoughts.EXPECT().GetByID(mock.Anything, item.ID.Hex()).Return(item, nil)
	tasks.EXPECT().Create(mock.Anything, mock.MatchedBy(func(in *task.CreateInput) bool {
		return in.ProjectID == "p1" && in.Title == "Buy paint" && in.Description == "white, 5l" && in.DueAt == "2026-12-01"
	})).Return(created, nil)
	tasks.EXPECT().SetTag(mock.Anything, created.ID.Hex(), "errands", "").Return(created, nil)
	thoughts.EXPECT().CrystallizeToTask(mock.Anything, item.ID.Hex(), "HOME-3").Return(item, nil)
	tasks.EXPECT().GetByID(mock.Anything, created.ID.Hex()).Return(created, nil)

	svc, err := New(thoughts, tasks, zap.NewNop())
	require.NoError(t, err)
	got, err := svc.Process(context.Background(), item.ID.Hex(), &ProcessInput{ProjectID: "p1", DueAt: "2026-12-01", Tags: []string{"errands"}})
	require.NoError(t, err)
	assert.Equal(t, "HOME-3", got.Key)
}

func TestProcess_Refusals(t *testing.T) {
	done := &thoughtmodel.Thought{ID: bson.NewObjectID(), Status: thoughtmodel.StatusCrystallized}
	open := &thoughtmodel.Thought{ID: bson.NewObjectID(), Status: thoughtmodel.StatusRaw, Content: "x"}
	thoughts := thoughtmocks.NewService(t)
	thoughts.EXPECT().GetByID(mock.Anything, done.ID.Hex()).Return(done, nil)
	thoughts.EXPECT().GetByID(mock.Anything, open.ID.Hex()).Return(open, nil)
	svc, err := New(thoughts, taskmocks.NewService(t), zap.NewNop())
	require.NoError(t, err)

	_, err = svc.Process(context.Background(), done.ID.Hex(), &ProcessInput{ProjectID: "p1"})
	require.ErrorContains(t, err, "already processed")
	_, err = svc.Process(context.Background(), open.ID.Hex(), &ProcessInput{})
	require.ErrorContains(t, err, "choose a project")
}

func TestProcess_RefusedTagDoesNotFailTheStep(t *testing.T) {
	item := &thoughtmodel.Thought{ID: bson.NewObjectID(), Content: "Fix CI", Status: thoughtmodel.StatusRaw}
	created := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}
	thoughts := thoughtmocks.NewService(t)
	tasks := taskmocks.NewService(t)
	thoughts.EXPECT().GetByID(mock.Anything, item.ID.Hex()).Return(item, nil)
	tasks.EXPECT().Create(mock.Anything, mock.Anything).Return(created, nil)
	tasks.EXPECT().SetTag(mock.Anything, created.ID.Hex(), "repo", "evil/x").Return(nil, errx.Validation("repo:evil/x is not a repo of this project"))
	tasks.EXPECT().SetTag(mock.Anything, created.ID.Hex(), "agent", "").Return(created, nil)
	tasks.EXPECT().Update(mock.Anything, created.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return in.Description != nil && strings.Contains(*in.Description, "Tags not set: repo:evil/x (repo:evil/x is not a repo of this project)")
	})).Return(created, nil)
	thoughts.EXPECT().CrystallizeToTask(mock.Anything, item.ID.Hex(), "HERO-9").Return(item, nil)
	tasks.EXPECT().GetByID(mock.Anything, created.ID.Hex()).Return(created, nil)

	svc, err := New(thoughts, tasks, zap.NewNop())
	require.NoError(t, err)
	got, err := svc.Process(context.Background(), item.ID.Hex(), &ProcessInput{ProjectID: "p1", Tags: []string{"repo:evil/x", "agent"}})
	require.NoError(t, err, "the item is processed once; no duplicate on retry")
	assert.Equal(t, "HERO-9", got.Key)
}
