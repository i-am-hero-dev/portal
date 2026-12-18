package view

import (
	"context"
	"net/url"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// recComments records what the form stored; Create is a plain comment,
// CreateTyped carries the type and whether notice was suppressed.
type recComments struct {
	fakeComments
	plain   []string
	typed   []string
	types   []string
	noNotes []bool
}

func (r *recComments) Create(_ context.Context, _, body string) (*model.Comment, error) {
	r.plain = append(r.plain, body)
	return &model.Comment{}, nil
}

func (r *recComments) CreateTyped(ctx context.Context, _, body, typ string) (*model.Comment, error) {
	r.typed, r.types = append(r.typed, body), append(r.types, typ)
	r.noNotes = append(r.noNotes, task.NoticeSuppressed(ctx))
	return &model.Comment{}, nil
}

func (*recComments) ListByTask(context.Context, string) ([]*model.Comment, error) { return nil, nil }

type fakeSender struct {
	err  error
	sent []string
}

func (f *fakeSender) SendCommand(_ context.Context, _, text string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.sent = append(f.sent, text)
	return "sess-1", nil
}

func commentApp(c *recComments, s task.CommandSender) *fiber.App {
	var opts []CommentOption
	if s != nil {
		opts = append(opts, WithCommands(s))
	}
	h := NewCommentHandler(c, fakeTasks{t: &model.Task{ID: bson.NewObjectID()}}, zap.NewNop(), opts...)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	h.RegisterRoutes(app)
	return app
}

// A command is sent to the session, then stored as a "command" comment
// without notice (the session already has it as a message).
func TestCreateComment_CommandSentThenStored(t *testing.T) {
	c, s := &recComments{}, &fakeSender{}
	status, _, _ := send(t, commentApp(c, s), "POST", "/tasks/"+bson.NewObjectID().Hex()+"/comments", url.Values{"body": {"run the tests"}, "kind": {"command"}})
	require.Equal(t, 200, status)
	assert.Equal(t, []string{"run the tests"}, s.sent)
	assert.Equal(t, []string{"command"}, c.types)
	assert.Equal(t, []bool{true}, c.noNotes)
	assert.Empty(t, c.plain)
}

// No session can receive it: 409, nothing stored, so htmx keeps the text.
func TestCreateComment_CommandWithoutChannel_StoresNothing(t *testing.T) {
	c := &recComments{}
	s := &fakeSender{err: errx.Conflict("session s has no iamhero channel")}
	status, _, body := send(t, commentApp(c, s), "POST", "/tasks/"+bson.NewObjectID().Hex()+"/comments", url.Values{"body": {"run the tests"}, "kind": {"command"}})
	assert.Equal(t, 409, status)
	assert.Contains(t, body, "no iamhero channel")
	assert.Empty(t, c.typed)
	assert.Empty(t, c.plain)
}

func TestCreateComment_CommentKindAndDefaultAreNotes(t *testing.T) {
	c, s := &recComments{}, &fakeSender{}
	app := commentApp(c, s)
	path := "/tasks/" + bson.NewObjectID().Hex() + "/comments"
	for _, kind := range []string{"comment", ""} {
		status, _, _ := send(t, app, "POST", path, url.Values{"body": {"note"}, "kind": {kind}})
		require.Equal(t, 200, status)
	}
	assert.Len(t, c.plain, 2)
	assert.Empty(t, s.sent, "a comment is never sent as a command")
}

func TestCreateComment_UnknownKindAndMissingSender(t *testing.T) {
	c := &recComments{}
	path := "/tasks/" + bson.NewObjectID().Hex() + "/comments"
	status, _, _ := send(t, commentApp(c, &fakeSender{}), "POST", path, url.Values{"body": {"x"}, "kind": {"shout"}})
	assert.Equal(t, 422, status)
	status, _, _ = send(t, commentApp(c, nil), "POST", path, url.Values{"body": {"x"}, "kind": {"command"}})
	assert.Equal(t, 422, status)
	assert.Empty(t, c.plain)
	assert.Empty(t, c.typed)
}
