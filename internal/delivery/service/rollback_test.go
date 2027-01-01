package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// Production goes from c back to a: what b and c brought is merged and not live,
// a task of a keeps its deploy and its time.
func TestService_Rollback(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	store := memStore{}
	ids := map[string]bson.ObjectID{}
	project, hidden := bson.NewObjectID(), bson.NewObjectID()
	for key, commits := range map[string][]string{"DEMO-1": {"a"}, "DEMO-2": {"b"}, "DEMO-3": {"a", "c"}, "SECRET-1": {"c"}} {
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: project}
		if key == "SECRET-1" {
			d.ProjectID = hidden
		}
		for _, c := range commits {
			d.AddCommit(&model.Commit{SHA: sha(c), OnDefault: true})
		}
		ids[key] = d.TaskID
		require.NoError(t, store.Save(ctx, d))
	}
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	svc, err := New(Config{Storage: store, Routes: routes{}, Tasks: tasks{}, Installs: installs{}, Logger: zap.NewNop(), Clock: func() time.Time { return now }})
	require.NoError(t, err)
	deploy := func(env, head string, commits ...string) {
		_, e := svc.Deploy(ctx, delivery.Deploy{Env: env, SHA: sha(head), Commits: commits})
		require.NoError(t, e)
	}
	first := now
	deploy("production", "a")
	now = now.Add(time.Hour)
	deploy("production", "c", sha("c"), sha("b"))
	deploy("staging", "c", sha("c"), sha("b"))

	scoped := areascope.With(ctx, &areascope.Scope{ProjectIDs: []bson.ObjectID{project}})
	back := delivery.Rollback{Env: "Production", Commits: []string{sha("c"), sha("b")}}
	res, err := svc.Rollback(scoped, back)
	require.NoError(t, err)
	assert.Empty(t, res.Tasks, "nothing was deployed")
	assert.ElementsMatch(t, []string{"DEMO-2", "DEMO-3"}, res.RolledBack, "a token limited to areas changes only their tasks")

	for key, live := range map[string]bool{"DEMO-1": true, "DEMO-2": false, "DEMO-3": false, "SECRET-1": true} {
		d, e := store.Find(ctx, ids[key])
		require.NoError(t, e)
		assert.Equal(t, live, d.Live(), key)
		assert.Equal(t, key != "DEMO-1", d.LiveIn("staging"), key)
		if key == "DEMO-1" {
			assert.Equal(t, first, d.Deploys[0].At, "live since its own deploy")
		}
	}
	res, err = svc.Rollback(scoped, back)
	require.NoError(t, err)
	assert.Empty(t, res.RolledBack, "sent twice")

	deploy("production", "c", sha("c"), sha("b"))
	d, err := store.Find(ctx, ids["DEMO-2"])
	require.NoError(t, err)
	assert.True(t, d.Live(), "shipped again")

	for _, bad := range []delivery.Rollback{{Env: "production"}, {Env: "a b", Commits: []string{sha("b")}}, {Env: "production", Commits: []string{"abc"}}} {
		_, err = svc.Rollback(ctx, bad)
		require.Error(t, err)
	}
}
