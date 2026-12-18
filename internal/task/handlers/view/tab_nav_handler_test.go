package view

import (
	"context"
	"io"
	"strings"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

type fakeBadges struct {
	active []string
	marks  []bool
}

func (f *fakeBadges) Badges(_ context.Context, _, _, active string, mark bool) (map[string]int, error) {
	f.active = append(f.active, active)
	f.marks = append(f.marks, mark)
	return map[string]int{"room": 2}, nil
}

func tabNavApp(t *testing.T) (*fiber.App, *fakeBadges, string) {
	t.Helper()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-7"}
	svc := mocks.NewService(t)
	svc.On("GetByID", mock.Anything, tk.ID.Hex()).Return(tk, nil).Maybe()
	svc.On("GetByID", mock.Anything, mock.Anything).Return(nil, errx.NotFound("task not found")).Maybe()
	b := &fakeBadges{}
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	NewTabNavHandler(svc, b).RegisterRoutes(app)
	return app, b, tk.ID.Hex()
}

func navGet(t *testing.T, app *fiber.App, path string) (code int, body string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", path, nil))
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

func TestTabNav_MarksOpenTabAndShowsBadges(t *testing.T) {
	app, b, id := tabNavApp(t)
	code, body := navGet(t, app, "/tasks/"+id+"/tab/nav?active=comments")
	require.Equal(t, 200, code)
	assert.Equal(t, []string{"comments"}, b.active)
	assert.Contains(t, body, `<span class="sr-only">2 new room lines since you last opened this tab</span>`)

	code, _ = navGet(t, app, "/tasks/"+id+"/tab/nav?active=bogus")
	assert.Equal(t, 422, code)
	code, _ = navGet(t, app, "/tasks/"+bson.NewObjectID().Hex()+"/tab/nav?active=room")
	assert.Equal(t, 404, code, "a task the caller cannot see marks nothing")
	assert.Len(t, b.active, 1)
}

func TestTabRoom_RendersCardWithRoomOpen(t *testing.T) {
	app, _, id := tabNavApp(t)
	code, body := navGet(t, app, "/tasks/"+id+"/tab/room")
	require.Equal(t, 200, code)
	assert.Contains(t, body, `<b aria-current="true">room</b>`)
	assert.Contains(t, body, "/room?embed=1")
}

// The room tab's first nav does not mark (mark=0); the nav the room log's
// room-shown event fetches does.
func TestTabNav_RoomMarksOnlyAfterLog(t *testing.T) {
	app, b, id := tabNavApp(t)
	code, body := navGet(t, app, "/tasks/"+id+"/tab/room")
	require.Equal(t, 200, code)
	assert.Contains(t, body, "/tab/nav?active=room&amp;mark=0", "first nav does not mark")
	assert.Contains(t, body, `hx-trigger="room-shown-HERO-7 from:body"`, "the log marks it")
	// The nav's own refresh on a push (a new comment, a room line) does not
	// mark either: after a failed log a push must keep the unread count.
	// The only marking nav is the room-shown loader.
	assert.Equal(t, 1, strings.Count(body, `/tab/nav?active=room"`), "only the room-shown loader marks")
	assert.Contains(t, body, `id="task-tab-nav" aria-label="Task sections" class="t-h relative pr-6" hx-get="/tasks/`+id+`/tab/nav?active=room&amp;mark=0"`)

	code, _ = navGet(t, app, "/tasks/"+id+"/tab/nav?active=room&mark=0")
	require.Equal(t, 200, code)
	code, _ = navGet(t, app, "/tasks/"+id+"/tab/nav?active=room")
	require.Equal(t, 200, code)
	assert.Equal(t, []bool{false, true}, b.marks)
}

// Without the seen store (nil badges) the room tab and the nav still work,
// with no counts.
func TestTabNav_NilBadgesStillServesTabs(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-7"}
	svc := mocks.NewService(t)
	svc.On("GetByID", mock.Anything, tk.ID.Hex()).Return(tk, nil)
	app := fiber.New()
	NewTabNavHandler(svc, nil).RegisterRoutes(app)

	code, body := navGet(t, app, "/tasks/"+tk.ID.Hex()+"/tab/room")
	require.Equal(t, 200, code)
	assert.Contains(t, body, "/room?embed=1")
	code, body = navGet(t, app, "/tasks/"+tk.ID.Hex()+"/tab/nav?active=room")
	require.Equal(t, 200, code)
	assert.NotContains(t, body, "t-tab-badge")
}
