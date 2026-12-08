package inbox

import (
	"context"
	"testing"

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

type noteRec struct{ taskID, body, typ string }

func (n *noteRec) CreateTyped(_ context.Context, taskID, body, typ string) (*taskmodel.Comment, error) {
	n.taskID, n.body, n.typ = taskID, body, typ
	return &taskmodel.Comment{}, nil
}

func TestAddToTask_NoteAndItemLeavesTheInbox(t *testing.T) {
	item := &thoughtmodel.Thought{ID: bson.NewObjectID(), Content: "https://x.com/hartistei\nяк він набрав підписників", Status: thoughtmodel.StatusRaw}
	target := &taskmodel.Task{ID: bson.NewObjectID(), Key: "XFACTORY-4"}
	thoughts := thoughtmocks.NewService(t)
	tasks := taskmocks.NewService(t)
	thoughts.EXPECT().GetByID(mock.Anything, item.ID.Hex()).Return(item, nil)
	tasks.EXPECT().GetByKey(mock.Anything, "XFACTORY-4").Return(target, nil)
	thoughts.EXPECT().CrystallizeToTask(mock.Anything, item.ID.Hex(), "XFACTORY-4").Return(item, nil)
	svc, err := New(thoughts, tasks, zap.NewNop())
	require.NoError(t, err)
	notes := &noteRec{}
	svc.SetComments(notes)

	got, err := svc.AddToTask(context.Background(), item.ID.Hex(), "XFACTORY-4")
	require.NoError(t, err)
	require.Equal(t, "XFACTORY-4", got.Key)
	require.Equal(t, target.ID.Hex(), notes.taskID)
	require.Equal(t, "From the inbox:\n\n"+item.Content, notes.body)
	require.Equal(t, taskmodel.CommentNote, notes.typ)
}

func TestAddToTask_ProcessedItemIsRefused(t *testing.T) {
	item := &thoughtmodel.Thought{ID: bson.NewObjectID(), Status: thoughtmodel.StatusCrystallized}
	thoughts := thoughtmocks.NewService(t)
	thoughts.EXPECT().GetByID(mock.Anything, item.ID.Hex()).Return(item, nil)
	svc, err := New(thoughts, taskmocks.NewService(t), zap.NewNop())
	require.NoError(t, err)
	svc.SetComments(&noteRec{})
	_, err = svc.AddToTask(context.Background(), item.ID.Hex(), "X-1")
	require.ErrorContains(t, err, "already processed")
}

func TestProcess_SomedayFilesAnIdea(t *testing.T) {
	item := &thoughtmodel.Thought{ID: bson.NewObjectID(), Content: "фільм фонтан 2006", Status: thoughtmodel.StatusRaw}
	created := &taskmodel.Task{ID: bson.NewObjectID(), Key: "LIFE-7"}
	thoughts := thoughtmocks.NewService(t)
	tasks := taskmocks.NewService(t)
	thoughts.EXPECT().GetByID(mock.Anything, item.ID.Hex()).Return(item, nil)
	tasks.EXPECT().Create(mock.Anything, mock.Anything).Return(created, nil)
	tasks.EXPECT().Update(mock.Anything, created.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
		return in.Status != nil && *in.Status == taskmodel.StatusSomeday
	})).Return(created, nil)
	thoughts.EXPECT().CrystallizeToTask(mock.Anything, item.ID.Hex(), "LIFE-7").Return(item, nil)
	tasks.EXPECT().GetByID(mock.Anything, created.ID.Hex()).Return(created, nil)
	svc, err := New(thoughts, tasks, zap.NewNop())
	require.NoError(t, err)
	_, err = svc.Process(context.Background(), item.ID.Hex(), &ProcessInput{ProjectID: "p1", Someday: true})
	require.NoError(t, err)
}
