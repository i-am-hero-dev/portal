package view

import (
	"errors"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// sharedPages opens the pages of tk, with sub as its subtask, in a space of several people.
type sharedPages struct {
	tk, sub  *model.Task
	comments []*model.Comment
}

func (p *sharedPages) open(t *testing.T, reader, path string, n *knownNames) string {
	t.Helper()
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, p.tk.ID.Hex()).Return(p.tk, nil).Maybe()
	tasks.EXPECT().ListSubtasks(mock.Anything, p.tk.ID.Hex()).Return([]*model.Task{p.sub}, nil).Maybe()
	comments := mocks.NewCommentService(t)
	comments.EXPECT().ListByTask(mock.Anything, p.tk.ID.Hex()).Return(p.comments, nil).Maybe()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(actor.WithPerson(tenant.Set(c.Context(), "space"), reader))
		return c.Next()
	})
	New(tasks, nil, zap.NewNop()).WithNames(n.mock).RegisterRoutes(app)
	NewCommentHandler(comments, tasks, zap.NewNop(), WithAuthorNames(n.mock)).RegisterRoutes(app)
	return get(t, app, "/tasks/"+p.tk.ID.Hex()+path)
}

func signedBy(who string) string { return `>\s*` + who + `\s*<` }

const (
	historyTab  = "/tab/history"
	activityLog = "/sheet?tab=activity&part=log"
	agentTab    = "/sheet?tab=agent"
)

// Alice owns the space and moved the task, Bob is a member who held it.
func TestPeople_EachReaderSeesTheirOwn(t *testing.T) {
	now := utc.Now()
	names := map[string]string{"alice": "Alice", "bob": "Bob"}
	claim := &model.Claim{ActorID: "bob", ActorType: "user", ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}
	moved := &sharedPages{tk: &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Claim: claim, StatusHistory: []model.StatusChange{
		{From: "todo", To: "review", ActorType: "user", ChangedBy: "alice", ChangedAt: now},
	}}, sub: &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Claim: claim}}
	ran := *claim
	ran.ExpiresAt = now.Add(-time.Minute)
	expired := &sharedPages{tk: &model.Task{ID: moved.tk.ID, Claim: &ran}, sub: &model.Task{ID: bson.NewObjectID(), Claim: &ran}}
	released := &sharedPages{tk: &model.Task{ID: moved.tk.ID, ClaimLog: []model.ClaimEvent{
		{Action: model.ClaimActionClaimed, ByID: "bob", ByType: "user", At: now},
		{Action: model.ClaimActionReleased, ByID: "alice", ByType: "user", Holder: "you", HolderID: "bob", At: now},
	}}, sub: moved.sub}

	for _, c := range []struct {
		pages      *sharedPages
		path       string
		alice, bob string // what each of them reads
	}{
		{moved, historyTab, signedBy("you"), signedBy("Alice")},
		{moved, activityLog, signedBy("you"), signedBy("Alice")},
		{moved, "", `title="Claimed by Bob"[\s\S]*claimed by Bob`, `title="Claimed by you"[\s\S]*claimed by you`},
		{moved, "/subtasks", `title="Claimed by Bob"[\s\S]*claimed by Bob`, `title="Claimed by you"[\s\S]*claimed by you`},
		{moved, agentTab, signedBy("Bob"), signedBy("you")},
		{expired, agentTab, signedBy("Bob"), signedBy("you")},
		{released, activityLog, signedBy("you") + `[\s\S]*released the claim of Bob`, signedBy("Alice") + `[\s\S]*released the claim of you`},
	} {
		for reader, want := range map[string]string{"alice": c.alice, "bob": c.bob} {
			n := newKnownNames(t, names, nil)
			assert.Regexp(t, want, c.pages.open(t, reader, c.path, n), "%s opens %q", reader, c.path)
			assert.LessOrEqual(t, len(n.asked), 1, "%s opens %q", reader, c.path)
		}
	}
	n := newKnownNames(t, names, nil)
	assert.NotContains(t, expired.open(t, "alice", "/subtasks", n), "Claimed by", "a claim that ran out has no chip")
	assert.Empty(t, n.asked, "nobody is shown, so nothing is read")
}

// The names of the comments, status changes and claims come from one read.
func TestActivity_OneReadOfTheNames(t *testing.T) {
	now := utc.Now()
	log := func(people ...string) *sharedPages {
		p := &sharedPages{tk: &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}}
		for _, id := range people {
			p.comments = append(p.comments, &model.Comment{AuthorID: id, AuthorType: "user", Type: "note", Body: "hello", CreatedAt: now})
			p.tk.StatusHistory = append(p.tk.StatusHistory, model.StatusChange{From: "todo", To: "review", ActorType: "user", ChangedBy: id, ChangedAt: now})
			p.tk.ClaimLog = append(p.tk.ClaimLog, model.ClaimEvent{Action: model.ClaimActionClaimed, ByID: id, ByType: "user", At: now})
		}
		p.tk.ClaimLog = append(p.tk.ClaimLog, model.ClaimEvent{Action: model.ClaimActionClaimed, ByID: "key", ByType: "agent", ByName: "planner", At: now})
		return p
	}

	n := newKnownNames(t, map[string]string{"bob": "<b>Bob</b>", "carol": "Carol"}, nil)
	page := log("alice", "bob", "carol", "bob").open(t, "alice", activityLog, n)
	assert.Equal(t, [][]string{{"bob", "carol"}}, n.asked)
	assert.Contains(t, page, "&lt;b&gt;Bob&lt;/b&gt;")
	assert.NotContains(t, page, "<b>Bob")

	n = newKnownNames(t, nil, nil)
	assert.Regexp(t, signedBy("you"), log("alice").open(t, "alice", activityLog, n))
	assert.Empty(t, n.asked, "only the reader and an agent acted")

	n = newKnownNames(t, nil, errors.New("no database"))
	assert.Regexp(t, signedBy("another member"), log("bob").open(t, "alice", activityLog, n))
}
