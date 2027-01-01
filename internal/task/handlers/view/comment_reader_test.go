package view

import (
	"context"
	"errors"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// knownNames is the names mock that answers with these names and keeps what it was asked.
type knownNames struct {
	mock  *mocks.Names
	asked [][]string
}

func newKnownNames(t *testing.T, names map[string]string, err error) *knownNames {
	t.Helper()
	k := &knownNames{mock: mocks.NewNames(t)}
	k.mock.EXPECT().DisplayNames(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, ids []string) (map[string]string, error) {
		k.asked = append(k.asked, ids)
		return names, err
	}).Maybe()
	return k
}

// Two people of one space read one comment: it says "you" only to the person who
// wrote it, in the comments, in the activity log and on the report card.
func TestComments_YouIsOnlyTheirAuthor(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-7"}
	comments := mocks.NewCommentService(t)
	comments.EXPECT().ListByTask(mock.Anything, tk.ID.Hex()).Return([]*model.Comment{
		{AuthorID: "alice", AuthorType: "user", Type: "note", Body: "please look", CreatedAt: utc.Now()},
		{AuthorID: "alice", AuthorType: "user", Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewOK, Summary: "fine"}, CreatedAt: utc.Now()},
	}, nil)
	open := func(reader, path string, n task.Names) string {
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error {
			c.SetContext(actor.WithPerson(tenant.Set(c.Context(), "space"), reader))
			return c.Next()
		})
		NewCommentHandler(comments, oneTask(t, tk), zap.NewNop(), WithAuthorNames(n)).RegisterRoutes(app)
		return get(t, app, "/tasks/"+tk.ID.Hex()+path)
	}
	signed := func(who string) string { return `>\s*` + who + `\s*<` }

	for _, path := range []string{"/tab/comments", "/sheet?tab=activity&part=log", "/report"} {
		alice := newKnownNames(t, map[string]string{"alice": "Alice"}, nil)
		own := open("alice", path, alice.mock)
		assert.Regexp(t, signed("you"), own, path)
		assert.NotContains(t, own, "Alice", path)
		assert.Empty(t, alice.asked, "nobody else wrote here, so nothing is read")

		bob := newKnownNames(t, map[string]string{"alice": "Alice"}, nil)
		theirs := open("bob", path, bob.mock)
		assert.NotRegexp(t, signed("you"), theirs, path)
		assert.Regexp(t, signed("Alice"), theirs, path)
		assert.Equal(t, [][]string{{"alice"}}, bob.asked, "one read for all comments")

		for _, n := range []*knownNames{newKnownNames(t, nil, nil), newKnownNames(t, nil, errors.New("no database"))} {
			unnamed := open("bob", path, n.mock)
			assert.NotRegexp(t, signed("you"), unnamed, path)
			assert.Regexp(t, signed("another member"), unnamed, path)
		}
	}
}
