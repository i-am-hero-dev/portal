package view

import (
	"context"
	"net/url"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// posted records what the form stored; Create is a plain comment,
// CreateTyped carries the type and whether notice was suppressed.
type posted struct {
	task    *model.Task
	plain   []string
	typed   []string
	types   []string
	noNotes []bool
	sent    []string // to the session
	sendErr error
}

func newPosted() *posted { return &posted{task: &model.Task{ID: bson.NewObjectID()}} }

// path is the comments of the task.
func (p *posted) path() string { return "/tasks/" + p.task.ID.Hex() + "/comments" }

// app is the comment routes; withSender says that commands can be sent.
func (p *posted) app(t *testing.T, withSender bool) *fiber.App {
	t.Helper()
	id := p.task.ID.Hex()
	c := noComments(t, p.task)
	c.EXPECT().Create(mock.Anything, id, mock.Anything).RunAndReturn(func(_ context.Context, _, body string) (*model.Comment, error) {
		p.plain = append(p.plain, body)
		return &model.Comment{}, nil
	}).Maybe()
	c.EXPECT().CreateTyped(mock.Anything, id, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _, body, typ string) (*model.Comment, error) {
		p.typed, p.types = append(p.typed, body), append(p.types, typ)
		p.noNotes = append(p.noNotes, task.NoticeSuppressed(ctx))
		return &model.Comment{}, nil
	}).Maybe()
	var opts []CommentOption
	if withSender {
		s := mocks.NewCommandSender(t)
		s.EXPECT().SendCommand(mock.Anything, id, mock.Anything).RunAndReturn(func(_ context.Context, _, text string) (string, error) {
			if p.sendErr != nil {
				return "", p.sendErr
			}
			p.sent = append(p.sent, text)
			return "sess-1", nil
		}).Maybe()
		opts = append(opts, WithCommands(s))
	}
	h := NewCommentHandler(c, oneTask(t, p.task), zap.NewNop(), opts...)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	h.RegisterRoutes(app)
	return app
}

// A command is sent to the session, then stored as a "command" comment
// without notice (the session already has it as a message).
func TestCreateComment_CommandSentThenStored(t *testing.T) {
	c := newPosted()
	status, _, _ := send(t, c.app(t, true), "POST", c.path(), url.Values{"body": {"run the tests"}, "kind": {"command"}})
	require.Equal(t, 200, status)
	assert.Equal(t, []string{"run the tests"}, c.sent)
	assert.Equal(t, []string{"command"}, c.types)
	assert.Equal(t, []bool{true}, c.noNotes)
	assert.Empty(t, c.plain)
}

// No session can receive it: 409, nothing stored, so htmx keeps the text.
func TestCreateComment_CommandWithoutChannel_StoresNothing(t *testing.T) {
	c := newPosted()
	c.sendErr = errx.Conflict("session s has no iamhero channel")
	status, _, body := send(t, c.app(t, true), "POST", c.path(), url.Values{"body": {"run the tests"}, "kind": {"command"}})
	assert.Equal(t, 409, status)
	assert.Contains(t, body, "no iamhero channel")
	assert.Empty(t, c.typed)
	assert.Empty(t, c.plain)
}

func TestCreateComment_CommentKindAndDefaultAreNotes(t *testing.T) {
	c := newPosted()
	app := c.app(t, true)
	path := c.path()
	for _, kind := range []string{"comment", ""} {
		status, _, _ := send(t, app, "POST", path, url.Values{"body": {"note"}, "kind": {kind}})
		require.Equal(t, 200, status)
	}
	assert.Len(t, c.plain, 2)
	assert.Empty(t, c.sent, "a comment is never sent as a command")
}

func TestCreateComment_UnknownKindAndMissingSender(t *testing.T) {
	c := newPosted()
	path := c.path()
	status, _, _ := send(t, c.app(t, true), "POST", path, url.Values{"body": {"x"}, "kind": {"shout"}})
	assert.Equal(t, 422, status)
	status, _, _ = send(t, c.app(t, false), "POST", path, url.Values{"body": {"x"}, "kind": {"command"}})
	assert.Equal(t, 422, status)
	assert.Empty(t, c.plain)
	assert.Empty(t, c.typed)
}
