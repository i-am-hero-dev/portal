//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/inboxtriage"
	"iamhero.dev/internal/llm/mocks"
	llmmodel "iamhero.dev/internal/llm/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// answering is a model that replies with reply (or fails with err) once.
func answering(t *testing.T, reply string, err error) (*mocks.Client, *llmmodel.CompletionRequest) {
	t.Helper()
	m, got := mocks.NewClient(t), &llmmodel.CompletionRequest{}
	var resp *llmmodel.CompletionResponse
	if err == nil {
		resp = &llmmodel.CompletionResponse{Content: reply}
	}
	m.EXPECT().Complete(mock.Anything, mock.Anything).
		Run(func(_ context.Context, req *llmmodel.CompletionRequest) { *got = *req }).Return(resp, err).Once()
	return m, got
}

func TestTriage_RealMongo(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_triage")
	ctx := context.Background()
	store := inboxtriage.NewStore(ses.Collection("thoughts"), ses.Collection("projects"), ses.Collection("tasks"), ses.Collection("contexts"))

	now := utc.Now()
	_, err := ses.Collection("projects").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "COOK"}, {Key: "name", Value: "Cooking"}, {Key: "description", Value: "recipes and shopping"}},
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "OLD"}, {Key: "name", Value: "Old"}, {Key: "status", Value: "dropped"}},
		// on hold (someday/maybe) is a valid filing target; finished ones are not
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "SOMEDAY"}, {Key: "name", Value: "Someday"}, {Key: "status", Value: "on_hold"}},
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "FIN"}, {Key: "name", Value: "Finished"}, {Key: "status", Value: "done"}},
		bson.D{{Key: "tenantID", Value: "bob"}, {Key: "key", Value: "BOB"}, {Key: "name", Value: "Bob's"}},
	})
	require.NoError(t, err)
	_, err = ses.Collection("contexts").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "name", Value: "computer"}, {Key: "description", Value: "at a desk with a laptop"}},
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "name", Value: "research"}, {Key: "description", Value: "розібратися, як готуються рецепти"}},
		bson.D{{Key: "tenantID", Value: "bob"}, {Key: "name", Value: "garage"}},
	})
	require.NoError(t, err)
	_, err = ses.Collection("tasks").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "COOK-4"}, {Key: "title", Value: "Порівняти два рецепти, що швидко готуються"}, {Key: "status", Value: "todo"}, {Key: "tags", Value: bson.A{bson.D{{Key: "key", Value: "research"}}, bson.D{{Key: "key", Value: "topic"}, {Key: "value", Value: "growth"}}, bson.D{{Key: "key", Value: "repo"}, {Key: "value", Value: "a/b"}}}}, {Key: "updatedAt", Value: now}},
		// closed tasks (done and cancelled alike) are never offered as duplicates
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "COOK-5"}, {Key: "title", Value: "рецепти що готуються: зроблено"}, {Key: "status", Value: "done"}, {Key: "updatedAt", Value: now}},
		bson.D{{Key: "tenantID", Value: "alice"}, {Key: "key", Value: "COOK-6"}, {Key: "title", Value: "рецепти що готуються: скасовано"}, {Key: "status", Value: "cancelled"}, {Key: "updatedAt", Value: now}},
		bson.D{{Key: "tenantID", Value: "bob"}, {Key: "key", Value: "BOB-1"}, {Key: "title", Value: "рецепти bob"}, {Key: "status", Value: "todo"}, {Key: "updatedAt", Value: now}},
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
	fresh := item("alice", "https://example.com/soup як у них вдався цей рецепт")
	item("alice", "already done", bson.E{Key: "status", Value: "crystallized"})
	item("alice", "old one", bson.E{Key: "createdAt", Value: now.Add(-60 * 24 * time.Hour)})
	item("alice", "has one", bson.E{Key: "triage", Value: bson.D{{Key: "title", Value: "x"}, {Key: "at", Value: now}}})
	item("alice", "Task review digest", bson.E{Key: "tags", Value: bson.A{thoughtmodel.TagNotice}}) // a notice for the owner is not an idea to triage

	pending, err := store.Pending(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 1, "only the fresh, unprocessed item without a triage, and not the owner's notice")
	require.Equal(t, fresh.Hex(), pending[0].ID)

	cc, err := store.Context(ctx, "alice", pending[0].Content)
	require.NoError(t, err)
	require.Len(t, cc.Projects, 2, "the tenant's projects that are not dropped or done: active and on hold")
	require.Equal(t, []string{"COOK", "SOMEDAY"}, []string{cc.Projects[0].Key, cc.Projects[1].Key}, "sorted by key")
	require.Equal(t, []inboxtriage.Task{{Key: "COOK-4", Title: "Порівняти два рецепти, що швидко готуються"}}, cc.Nearby)
	require.Equal(t, []string{"topic:growth"}, cc.Tags, "only topics; plain tags come from the registry, run plumbing never")
	require.Equal(t, []inboxtriage.ContextTag{
		{Name: "research", Description: "розібратися, як готуються рецепти"},
		{Name: "computer", Description: "at a desk with a laptop"},
	}, cc.Contexts, "the tenant's registry, the context closest to the item first")

	// S1/S2: a good answer is stored, checked.
	f, asked := answering(t, `{"project_key":"COOK","title":"Записати рецепт супу","tags":["research"],"type":"research","duplicate_of":"COOK-4","reason":"рецепт супу"}`, nil)
	tr := &inboxtriage.Triager{Store: store, LLM: f}
	require.NoError(t, tr.One(ctx, pending[0]))
	require.Equal(t, inboxtriage.Model, asked.AnthropicModel)
	require.Contains(t, asked.Messages[0].Content, "COOK-4")
	got := loadTriage(t, ses, fresh)
	require.Equal(t, "COOK", got.ProjectKey)
	require.Equal(t, "COOK-4", got.DuplicateOf)
	require.False(t, got.At.IsZero())
	pending, err = store.Pending(ctx)
	require.NoError(t, err)
	require.Empty(t, pending, "triaged once")

	// S3: the model is down → an error is stored, nothing is shown, and the
	// item comes back after an hour.
	down := item("alice", "ще одна думка")
	unavailable, _ := answering(t, "", errors.New("503"))
	require.NoError(t, (&inboxtriage.Triager{Store: store, LLM: unavailable}).One(ctx, inboxtriage.Item{TenantID: "alice", ID: down.Hex(), Content: "ще одна думка"}))
	failed := loadTriage(t, ses, down)
	require.Contains(t, failed.Error, "model: 503")
	require.False(t, failed.Useful())
	pending, err = store.Pending(ctx)
	require.NoError(t, err)
	require.Empty(t, pending, "a fresh failure waits for the retry interval")
	_, err = ses.Collection("thoughts").UpdateOne(ctx, bson.D{{Key: "_id", Value: down}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "triage.at", Value: now.Add(-2 * time.Hour)}}}})
	require.NoError(t, err)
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
