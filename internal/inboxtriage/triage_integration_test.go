//go:build integration

package inboxtriage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/llm"
	llmmodel "iamhero.dev/internal/llm/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// fakeLLM answers with reply (or fails with err) and keeps the prompt.
type fakeLLM struct {
	llm.Client
	reply  string
	err    error
	prompt string
	model  string
}

func (f *fakeLLM) Complete(_ context.Context, req *llmmodel.CompletionRequest) (*llmmodel.CompletionResponse, error) {
	f.prompt, f.model = req.Messages[0].Content, req.AnthropicModel
	if f.err != nil {
		return nil, f.err
	}
	return &llmmodel.CompletionResponse{Content: f.reply}, nil
}

func TestTriage_RealMongo(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_triage")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	store := NewStore(ses.Collection("thoughts"), ses.Collection("projects"), ses.Collection("tasks"))

	now := utc.Now()
	_, err = ses.Collection("projects").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "XFACTORY"}, {Key: "name", Value: "X Factory"}, {Key: "description", Value: "@ukrroot growth"}},
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "OLD"}, {Key: "name", Value: "Old"}, {Key: "status", Value: "dropped"}},
		bson.D{{Key: "tenantID", Value: "bob"}, {Key: "key", Value: "BOB"}, {Key: "name", Value: "Bob's"}},
	})
	require.NoError(t, err)
	_, err = ses.Collection("tasks").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "XFACTORY-4"}, {Key: "title", Value: "Розібрати два акаунти, що швидко виросли"}, {Key: "status", Value: "todo"}, {Key: "tags", Value: bson.A{bson.D{{Key: "key", Value: "research"}}, bson.D{{Key: "key", Value: "repo"}, {Key: "value", Value: "a/b"}}}}, {Key: "updatedAt", Value: now}},
		bson.D{{Key: "tenantID", Value: "bob"}, {Key: "key", Value: "BOB-1"}, {Key: "title", Value: "акаунти bob"}, {Key: "status", Value: "todo"}, {Key: "updatedAt", Value: now}},
	})
	require.NoError(t, err)
	item := func(tenantID, content string, extra ...bson.E) bson.ObjectID {
		d := bson.D{{Key: "tenantID", Value: tenantID}, {Key: "content", Value: content}, {Key: "status", Value: "raw"}, {Key: "createdAt", Value: now}}
		for _, e := range extra { // replace a default field, add a new one
			found := false
			for i := range d {
				if d[i].Key == e.Key {
					d[i], found = e, true
				}
			}
			if !found {
				d = append(d, e)
			}
		}
		res, ierr := ses.Collection("thoughts").InsertOne(ctx, d)
		require.NoError(t, ierr)
		return res.InsertedID.(bson.ObjectID)
	}
	fresh := item("alice", "https://x.com/hartistei як він набрав стільки підписників на акаунт")
	item("alice", "already done", bson.E{Key: "status", Value: "crystallized"})
	item("alice", "old one", bson.E{Key: "createdAt", Value: now.Add(-60 * 24 * time.Hour)})
	item("alice", "has one", bson.E{Key: "triage", Value: bson.D{{Key: "title", Value: "x"}, {Key: "at", Value: now}}})

	pending, err := store.Pending(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 1, "only the fresh, unprocessed item without a triage")
	require.Equal(t, fresh.Hex(), pending[0].ID)

	cc, err := store.Context(ctx, "alice", pending[0].Content)
	require.NoError(t, err)
	require.Len(t, cc.Projects, 1, "the tenant's live projects only")
	require.Equal(t, []Task{{Key: "XFACTORY-4", Title: "Розібрати два акаунти, що швидко виросли"}}, cc.Nearby)
	require.Equal(t, []string{"research"}, cc.Tags, "run plumbing tags are not filing labels")

	// S1/S2: a good answer is stored, checked.
	f := &fakeLLM{reply: `{"project_key":"XFACTORY","title":"Розібрати акаунт @hartistei","tags":["research"],"type":"research","duplicate_of":"XFACTORY-4","reason":"ріст X-акаунта"}`}
	tr := &Triager{Store: store, LLM: f}
	require.NoError(t, tr.One(ctx, pending[0]))
	require.Equal(t, Model, f.model)
	require.Contains(t, f.prompt, "XFACTORY-4")
	got := loadTriage(t, ses, fresh)
	require.Equal(t, "XFACTORY", got.ProjectKey)
	require.Equal(t, "XFACTORY-4", got.DuplicateOf)
	require.False(t, got.At.IsZero())
	pending, err = store.Pending(ctx)
	require.NoError(t, err)
	require.Empty(t, pending, "triaged once")

	// S3: the model is down → an error is stored, nothing is shown, and the
	// item comes back after an hour.
	down := item("alice", "ще одна думка")
	require.NoError(t, (&Triager{Store: store, LLM: &fakeLLM{err: errors.New("503")}}).One(ctx, Item{TenantID: "alice", ID: down.Hex(), Content: "ще одна думка"}))
	failed := loadTriage(t, ses, down)
	require.Contains(t, failed.Error, "model: 503")
	require.False(t, failed.Useful())
	store.now = func() time.Time { return now.Add(2 * time.Hour) }
	pending, err = store.Pending(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.Equal(t, down.Hex(), pending[0].ID)
}

func loadTriage(t *testing.T, ses *mg.Session, id bson.ObjectID) *thoughtmodel.Triage {
	t.Helper()
	var th thoughtmodel.Thought
	require.NoError(t, ses.Collection("thoughts").FindOne(context.Background(), bson.D{{Key: "_id", Value: id}}).Decode(&th))
	require.NotNil(t, th.Triage)
	return th.Triage
}
