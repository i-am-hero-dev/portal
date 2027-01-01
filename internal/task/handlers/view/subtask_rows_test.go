package view_test

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/handlers/view"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// storedTiers is the tiers mock that answers with the predicted tier stored on each task.
func storedTiers(t *testing.T) *viewmocks.TierViews {
	t.Helper()
	m := viewmocks.NewTierViews(t)
	m.EXPECT().TaskViews(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, tasks []*model.Task) ([]tasktier.TaskView, error) {
		out := make([]tasktier.TaskView, len(tasks))
		for i, t := range tasks {
			if t.Tier != nil {
				out[i] = tasktier.TaskView{Values: *t.Tier, Effective: tasktier.Effective{Applies: true, Known: true, Names: []string{t.Tier.Predicted}}}
			}
		}
		return out, nil
	})
	return m
}

// lightRows names the embedded mock, so that the field does not hide its method.
type lightRows = mocks.SubtaskRows

// since is the time of the request, the one part of a page that always differs.
var since = regexp.MustCompile(`data-live-since="\d+"`)

// The subtask section is the same from the light read, which has no long texts,
// and from whole tasks.
func TestSubtasks_RowsNeedNoLongTexts(t *testing.T) {
	now := utc.Now()
	parent := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Title: "Parent"}
	whole := []*model.Task{
		{Status: model.StatusHold, HeldFrom: model.StatusInProgress, Questions: []model.Question{{ID: "Q1", Text: "Which one?", AskedAt: now}}},
		{Status: model.StatusReview, DependsOn: []bson.ObjectID{bson.NewObjectID()}},
		{Status: model.StatusTodo, Tier: &tasktier.Values{Predicted: "small"}, ReviewHold: &model.ReviewHold{SHA: "0123456789", StartedAt: now, ExpiresAt: now.Add(time.Hour)}},
	}
	var light []*model.Task
	for i, x := range whole {
		x.ID, x.ParentTaskID, x.Key = bson.NewObjectID(), &parent.ID, "DEMO-"+string(rune('2'+i))
		x.Title, x.Description = "A step", strings.Repeat("long ", 200)
		row := *x
		row.Description = ""
		light = append(light, &row)
	}
	holds := mocks.NewHolds(t)
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(map[bson.ObjectID]*task.Held{
		whole[0].ID: {Reasons: []model.HeldReason{{Kind: model.HeldWindow, Text: "a day of numbers"}}},
	}, nil)
	open := func(svc task.Service, path string) string {
		app := newApp()
		view.New(svc, nil, zap.NewNop()).WithHolds(holds).WithTierViews(storedTiers(t)).RegisterRoutes(app)
		code, body := ask(t, app, alice, "GET "+path, "")
		require.Equal(t, http.StatusOK, code, body)
		return body
	}
	for _, path := range []string{"/tasks/" + parent.ID.Hex() + "/subtasks", "/tasks/" + parent.ID.Hex()} {
		full, slim := mocks.NewService(t), mocks.NewService(t)
		rows := mocks.NewSubtaskRows(t)
		if !strings.HasSuffix(path, "/subtasks") {
			full.EXPECT().GetByID(mock.Anything, parent.ID.Hex()).Return(parent, nil)
			slim.EXPECT().GetByID(mock.Anything, parent.ID.Hex()).Return(parent, nil)
		}
		full.EXPECT().ListSubtasks(mock.Anything, parent.ID.Hex()).Return(whole, nil).Once()
		rows.EXPECT().SubtaskRows(mock.Anything, parent.ID.Hex()).Return(light, nil).Once()

		want := open(full, path)
		got := open(struct {
			*mocks.Service
			*lightRows
		}{slim, rows}, path)
		for _, shown := range []string{"DEMO-2", "a day of numbers", "small"} {
			require.Contains(t, want, shown, path)
		}
		require.Equal(t, since.ReplaceAllString(want, ""), since.ReplaceAllString(got, ""), path)
	}
}
