package view

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/task"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// sheetReads is the mocks behind the sheet and what it read from them.
type sheetReads struct {
	loads  int
	panels []task.CommentPanel
}

// handler is the comment handler of tk; its comments come by the projected read only.
func (r *sheetReads) handler(t *testing.T, tk *model.Task, opts ...CommentOption) *CommentHandler {
	t.Helper()
	tasks, panels := mocks.NewService(t), viewmocks.NewPanelReader(t)
	tasks.EXPECT().GetByID(mock.Anything, tk.ID.Hex()).RunAndReturn(func(context.Context, string) (*model.Task, error) {
		r.loads++
		return tk, nil
	})
	panels.EXPECT().PanelComments(mock.Anything, tk, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *model.Task, panel task.CommentPanel) ([]*model.Comment, error) {
			r.panels = append(r.panels, panel)
			return nil, nil
		})
	comments := struct {
		*mocks.CommentService
		*viewmocks.PanelReader
	}{mocks.NewCommentService(t), panels}
	return NewCommentHandler(comments, tasks, zap.NewNop(), opts...)
}

func TestSheetLogRefresh_ReadsTaskOnceAndSkipsSessions(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	reads := &sheetReads{}
	app := fiber.New()
	// A transcript reader is wired, and a log-only refresh must not call it: the mock expects nothing.
	reads.handler(t, tk, WithTranscripts(eventmocks.NewTranscriptReader(t))).RegisterRoutes(app)
	body := get(t, app, "/tasks/"+tk.ID.Hex()+"/sheet?tab=activity&part=log")
	require.Contains(t, body, `id="task-log"`)
	require.NotContains(t, body, `id="task-sheet"`)
	require.Equal(t, 1, reads.loads)
	require.Equal(t, []task.CommentPanel{task.ActivityComments}, reads.panels)
}

// An old link to a tab that is gone opens Activity, and so do the later refreshes.
func TestSheet_ATabThatIsGoneShowsActivity(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	for _, tab := range []string{"debug", "nonsense", ""} {
		reads := &sheetReads{}
		app := fiber.New()
		reads.handler(t, tk).RegisterRoutes(app)
		body := get(t, app, "/tasks/"+tk.ID.Hex()+"/sheet?tab="+tab)
		require.Contains(t, body, `id="stab-activity" class="t-stab-on" aria-current="page"`, tab)
		require.Contains(t, body, `hx-get="/tasks/`+tk.ID.Hex()+`/sheet?tab=activity"`, tab)
		require.Contains(t, body, `id="task-log"`, tab)
		require.Contains(t, body, `id="gtd-schedule"`, tab)
		require.NotContains(t, body, "tab=debug", tab)
		require.Equal(t, []task.CommentPanel{task.ActivityComments}, reads.panels, tab)
	}
}
