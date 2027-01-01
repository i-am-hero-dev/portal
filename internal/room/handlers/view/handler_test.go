package view_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/room"
	viewhandler "iamhero.dev/internal/room/handlers/view"
	"iamhero.dev/internal/room/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

var (
	taskID    = bson.NewObjectID()
	projectID = bson.NewObjectID()
)

type fakeRooms struct {
	lines  []model.Line
	posted []room.OwnerInput
	// hidden is the room the caller cannot see.
	hidden string
	// membersErr makes Members fail; delivery is what PostAsOwner and
	// RetryOwnerLine report (nil: everybody got it); retried counts retries.
	membersErr error
	delivery   *model.Delivery
	retried    []string
}

func (f *fakeRooms) Read(_ context.Context, in *room.ReadInput) ([]model.Line, error) {
	if in.Room == f.hidden {
		return nil, errx.NotFound("no such room")
	}
	return f.lines, nil
}

func (f *fakeRooms) Members(_ context.Context, name string) ([]model.Member, error) {
	if name == f.hidden {
		return nil, errx.NotFound("no such room")
	}
	if f.membersErr != nil {
		return nil, f.membersErr
	}
	return []model.Member{{Session: "abcdef123456", Name: "alpha", Machine: "mac1", Why: []model.Why{model.WhyHeldTask}}}, nil
}

func (f *fakeRooms) PostAsOwner(_ context.Context, in *room.OwnerInput) (*model.Line, *model.Delivery, error) {
	if in.Room == f.hidden {
		return nil, nil, errx.NotFound("no such room")
	}
	f.posted = append(f.posted, *in)
	f.lines = append(f.lines, model.Line{ID: bson.NewObjectID(), Kind: model.KindRequest, FromOwner: true, Text: in.Text, CreatedAt: utc.Now()})
	l := &f.lines[len(f.lines)-1]
	return l, f.deliveryOf(l.ID.Hex()), nil
}

func (f *fakeRooms) RetryOwnerLine(_ context.Context, name, lineID string) (*model.Delivery, error) {
	if name == f.hidden {
		return nil, errx.NotFound("no such room")
	}
	f.retried = append(f.retried, lineID)
	return &model.Delivery{LineID: lineID, Members: 2, Sent: 2}, nil
}

func (f *fakeRooms) deliveryOf(id string) *model.Delivery {
	if f.delivery == nil {
		return &model.Delivery{LineID: id, Members: 1, Sent: 1}
	}
	d := *f.delivery
	d.LineID = id
	return &d
}

type fakeTasks struct{}

func (fakeTasks) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	if id != taskID.Hex() {
		return nil, errx.NotFound("task not found")
	}
	return &taskmodel.Task{ID: taskID, Key: "HERO-7"}, nil
}

type fakeProjects struct{}

func (fakeProjects) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if id != projectID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return &projectmodel.Project{ID: projectID, Key: "HERO"}, nil
}

func newApp(rooms *fakeRooms) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		code := http.StatusInternalServerError
		var de *errx.Error
		if errors.As(err, &de) {
			code = errx.HTTPStatus(err)
		}
		return c.Status(code).SendString(err.Error())
	}})
	viewhandler.New(rooms, fakeTasks{}, fakeProjects{}, zap.NewNop()).RegisterRoutes(app)
	return app
}

func do(t *testing.T, app *fiber.App, method, path, body string, htmx bool) (code int, out string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

func form(text string) string { return url.Values{"text": {text}}.Encode() }

func TestRoomHandler_RendersPanelOnTaskAndProject(t *testing.T) {
	rooms := &fakeRooms{lines: []model.Line{{ID: bson.NewObjectID(), Kind: model.KindSay, Author: "alpha", Machine: "mac1", Text: "hi", CreatedAt: time.Now().UTC()}}}
	app := newApp(rooms)
	code, body := do(t, app, "GET", "/tasks/"+taskID.Hex()+"/room", "", true)
	require.Equal(t, 200, code)
	assert.Contains(t, body, "#HERO-7")
	assert.Contains(t, body, "alpha · mac1")
	assert.Contains(t, body, `hx-post="/tasks/`+taskID.Hex()+`/room/post"`)

	code, body = do(t, app, "GET", "/projects/"+projectID.Hex()+"/room/log", "", true)
	require.Equal(t, 200, code)
	assert.Contains(t, body, "#HERO")
	assert.NotContains(t, body, "room-form", "the log part has no post field: a push must not replace typing")
}

func TestRoomHandler_Post(t *testing.T) {
	rooms := &fakeRooms{}
	app := newApp(rooms)
	code, body := do(t, app, "POST", "/tasks/"+taskID.Hex()+"/room/post", form("  please look at this  "), true)
	require.Equal(t, 200, code)
	require.Len(t, rooms.posted, 1)
	assert.Equal(t, "HERO-7", rooms.posted[0].Room)
	assert.Equal(t, "please look at this", rooms.posted[0].Text)
	assert.Contains(t, body, "please look at this")
	assert.Contains(t, body, ">you<")
}

func TestRoomHandler_Post_RejectsBadText(t *testing.T) {
	rooms := &fakeRooms{}
	app := newApp(rooms)
	for name, text := range map[string]string{"empty": "", "blank": "   ", "too long": strings.Repeat("я", 2001)} {
		code, _ := do(t, app, "POST", "/projects/"+projectID.Hex()+"/room/post", form(text), true)
		assert.Equal(t, 422, code, name)
	}
	code, _ := do(t, app, "POST", "/projects/"+projectID.Hex()+"/room/post", form(strings.Repeat("я", 2000)), true)
	assert.Equal(t, 200, code, "2000 characters is the limit, not 2000 bytes")
	assert.Len(t, rooms.posted, 1)
}

func TestRoomHandler_Post_NeedsHTMXRequest(t *testing.T) {
	rooms := &fakeRooms{}
	code, _ := do(t, newApp(rooms), "POST", "/tasks/"+taskID.Hex()+"/room/post", form("x"), false)
	assert.Equal(t, 403, code)
	assert.Empty(t, rooms.posted)
}

func TestRoomHandler_NotFound(t *testing.T) {
	rooms := &fakeRooms{hidden: "HERO-7"}
	app := newApp(rooms)
	other := bson.NewObjectID().Hex()
	for _, tc := range []struct{ method, path string }{
		{"GET", "/tasks/" + other + "/room"},              // task the caller cannot see
		{"GET", "/projects/" + other + "/room/log"},       // project the caller cannot see
		{"POST", "/tasks/" + other + "/room/post"},        // post to it
		{"GET", "/tasks/" + taskID.Hex() + "/room"},       // room the service hides
		{"POST", "/tasks/" + taskID.Hex() + "/room/post"}, // post to a hidden room
	} {
		code, _ := do(t, app, tc.method, tc.path, form("x"), true)
		assert.Equal(t, 404, code, tc.method+" "+tc.path)
	}
	assert.Empty(t, rooms.posted)
}

func TestRoomHandler_AgentTextIsEscaped(t *testing.T) {
	lines := make([]model.Line, 0, 3)
	for _, p := range []string{`<img src=x onerror=alert(1)>`, `<script>alert(1)</script>`, `[x](javascript:alert(1))`} {
		lines = append(lines, model.Line{ID: bson.NewObjectID(), Kind: model.KindSay, Author: p, Machine: p, Text: p, CreatedAt: time.Now().UTC()})
	}
	_, body := do(t, newApp(&fakeRooms{lines: lines}), "GET", "/tasks/"+taskID.Hex()+"/room", "", true)
	assert.NotContains(t, body, "<img src=x")
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, `href="javascript:`)
}
