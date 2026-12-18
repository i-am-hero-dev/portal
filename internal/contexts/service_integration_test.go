package contexts_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/seed/migrations"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// fakeEmbed maps topics to fixed directions: anything about a computer or a
// disk points the same way, a phone another way. down makes it fail.
type fakeEmbed struct{ down bool }

func (f *fakeEmbed) Model() string { return "fake" }

func (f *fakeEmbed) Embed(_ context.Context, texts []string) ([][]float32, error) {
	if f.down {
		return nil, errors.New("down")
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		t = strings.ToLower(t)
		switch {
		case strings.Contains(t, "computer") || strings.Contains(t, "disk"):
			out[i] = []float32{1, 0.1, 0}
		case strings.Contains(t, "phone"):
			out[i] = []float32{0, 1, 0}
		default:
			out[i] = []float32{0, 0, 1}
		}
	}
	return out, nil
}

func setup(t *testing.T) (*mg.Session, *contexts.Service, *fakeEmbed, context.Context) {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_contexts")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	store := contexts.NewStore(ses.Collection(contexts.Collection))
	require.NoError(t, store.EnsureIndexes(ctx))
	emb := &fakeEmbed{}
	svc, err := contexts.NewService(store, emb, zap.NewNop())
	require.NoError(t, err)
	agent := actor.Set(tenant.Set(ctx, "t1"), actor.Actor{ID: "tok", Type: actor.TypeAgent})
	return ses, svc, emb, agent
}

// TestService_Create_RefusesNearDuplicate: disk overlaps computer and is
// refused with computer named; phone is new; a dead embedder stores unchecked.
func TestService_Create_RefusesNearDuplicate(t *testing.T) {
	_, svc, emb, ctx := setup(t)
	_, err := svc.Create(ctx, "computer", "work at a computer with the dev tools")
	require.NoError(t, err)
	_, err = svc.Create(ctx, "disk", "anything with the disks of the computer")
	require.ErrorContains(t, err, "computer (")
	_, err = svc.Create(ctx, "phone", "calls, away from a desk")
	require.NoError(t, err)
	_, err = svc.Create(ctx, "computer", "again the same computer")
	require.Error(t, err, "an existing name is a conflict")
	_, err = svc.Create(ctx, "short", "too short")
	require.Error(t, err)

	emb.down = true
	c, err := svc.Create(ctx, "garden", "work outside in the garden")
	require.NoError(t, err)
	assert.True(t, c.Unchecked)
	emb.down = false

	r, err := svc.Rank(ctx, "replace the disk in the computer")
	require.NoError(t, err)
	require.Len(t, r, 3)
	assert.Equal(t, "computer", r[0].Name)
}

// TestGate_AgentNeedsExistingContext_PersonRegistersOne covers the set_tag
// gate and the migration bootstrap.
func TestGate_AgentNeedsExistingContext_PersonRegistersOne(t *testing.T) {
	ses, svc, _, ctx := setup(t)
	_, err := svc.Create(ctx, "computer", "work at a computer with the dev tools")
	require.NoError(t, err)
	g := contexts.Gate{Contexts: svc}
	task := &taskmodel.Task{Title: "clean the disk"}

	require.NoError(t, g.CheckTag(ctx, task, taskmodel.TagPair{Key: "computer"}))
	require.NoError(t, g.CheckTag(ctx, task, taskmodel.TagPair{Key: "person", Value: "anna"}), "key:value is not a context")
	err = g.CheckTag(ctx, task, taskmodel.TagPair{Key: "disk"})
	require.ErrorContains(t, err, "Closest for this task: computer")
	require.ErrorContains(t, err, "create_context")

	person := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "t1", Type: actor.TypeUser})
	require.NoError(t, g.CheckTag(person, task, taskmodel.TagPair{Key: "disk"}))
	ok, err := svc.Exists(ctx, "disk")
	require.NoError(t, err)
	assert.True(t, ok, "the owner's tag registers the context")

	// Migration: plain tags in use become contexts, needing a description.
	_, err = ses.Collection("tasks").InsertOne(ctx, bson.D{{Key: "tenantID", Value: "t1"}, {Key: "tags", Value: bson.A{
		bson.D{{Key: "key", Value: "gpu-box"}}, bson.D{{Key: "key", Value: "repo"}, {Key: "value", Value: "a/b"}}, bson.D{{Key: "key", Value: "computer"}},
	}}})
	require.NoError(t, err)
	m := migrations.Contexts(ses)
	require.NoError(t, m.Up(ctx))
	require.NoError(t, m.Up(ctx), "re-run is a no-op")
	r, err := svc.Rank(ctx, "")
	require.NoError(t, err)
	names := map[string]bool{}
	for _, c := range r {
		names[c.Name] = c.NeedsDescription
	}
	assert.Equal(t, map[string]bool{"computer": false, "disk": true, "gpu-box": true}, names)

	// create_context fills in a context that had no description.
	c, err := svc.Create(ctx, "gpu-box", "the home GPU server for local models")
	require.NoError(t, err)
	assert.Equal(t, "the home GPU server for local models", c.Description)
}
