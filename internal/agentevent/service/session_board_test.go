package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type oneRun struct{ run *runnermodel.Run }

func (o oneRun) RecentHosted(context.Context, string, time.Time, time.Time, int64) ([]*runnermodel.Run, error) {
	return []*runnermodel.Run{o.run}, nil
}

func (o oneRun) Get(context.Context, string, bson.ObjectID) (*runnermodel.Run, error) {
	return o.run, nil
}

func (o oneRun) RecentCalls(context.Context, bson.ObjectID, int) ([]runnermodel.SessionEvent, error) {
	return []runnermodel.SessionEvent{
		{Payload: `{"kind":"tool_result","tool":{"id":"2","output":"SECRET-ANSWER","is_error":true}}`},
		{Payload: `{"kind":"tool_use","time":"2026-05-04T10:00:05Z","tool":{"id":"2","name":"Bash","input":{"command":"make test\nsecond line"}}}`},
		{Payload: `{"kind":"tool_use","tool":{"id":"1"`, Truncated: true},
		{Payload: `{"kind":"tool_use","time":"2026-05-04T10:00:00Z","tool":{"id":"1","name":"Read","input":{"file_path":"/work/demo/README.md"}}}`},
	}, nil
}

// The log of a hosted run has the short summary of a call and whether it
// failed, never its answer; another member of the tenant does not get it.
func TestSessionBoard_HostedRun(t *testing.T) {
	o := oneRun{&runnermodel.Run{ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "alice", KeeperSession: true}}
	b := &service.SessionBoard{Runs: o, Calls: o}
	ctx := tenant.Set(context.Background(), "alice")
	_, log, err := b.HostedRun(ctx, o.run.ID)
	require.NoError(t, err)
	require.Len(t, log, 2)
	assert.Equal(t, "Bash", log[0].Tool)
	assert.Equal(t, "make test", log[0].Summary)
	assert.True(t, log[0].Failed)
	assert.False(t, log[1].Failed)

	o.run.OwnerID = "bob"
	_, _, err = b.HostedRun(ctx, o.run.ID)
	assert.Equal(t, 404, errx.HTTPStatus(err))
	o.run.OwnerID, o.run.KeeperSession = "alice", false
	_, _, err = b.HostedRun(ctx, o.run.ID)
	assert.Equal(t, 404, errx.HTTPStatus(err), "a run without a hosted session has no log")
}

// A stored event says that its tool failed, so the log can mark it.
func TestIngest_MarksAFailedTool(t *testing.T) {
	store := newMemStore()
	svc := newSvc(t, store)
	ctx := tenant.Set(context.Background(), "alice")
	bad := hook("PostToolUse", "Bash", "")
	bad["tool_response"] = map[string]any{"isError": true}
	ingest(ctx, t, svc, bad)
	ingest(ctx, t, svc, hook("PostToolUse", "Bash", ""))
	ingest(ctx, t, svc, hook("PostToolUseFailure", "Bash", ""))
	require.Len(t, store.events, 3)
	assert.True(t, store.events[2].Failed)
	assert.True(t, store.events[0].Failed)
	assert.False(t, store.events[1].Failed)
}

type fixedSessions struct {
	agentevent.SessionList
	rows []model.SessionRow
}

func (f fixedSessions) ListSessions(context.Context) ([]model.SessionRow, error) { return f.rows, nil }

func (f fixedSessions) GetSession(_ context.Context, id string) (*model.SessionRow, error) {
	for i := range f.rows {
		if f.rows[i].SessionID == id {
			return &f.rows[i], nil
		}
	}
	return nil, agentevent.ErrSessionNotFound
}

type fixedRoles struct {
	roles map[string][]model.ProjectRole
	keys  map[bson.ObjectID]string
}

func (f fixedRoles) SessionRoles(context.Context) (model.Roles, error) {
	out := model.Roles{}
	for id, in := range f.roles {
		out[id] = append([]model.ProjectRole(nil), in...)
	}
	return out, nil
}

func (f fixedRoles) ProjectKeys(context.Context) (map[bson.ObjectID]string, error) {
	return f.keys, nil
}

// A session can get tasks in one project and review in another, and one that only
// an orchestrator uses belongs to its project too.
func TestSessionBoard_RolesByProject(t *testing.T) {
	demo, shop, gone := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	row := func(id string) model.SessionRow { return model.SessionRow{Session: model.Session{SessionID: id}} }
	r := fixedRoles{keys: map[bson.ObjectID]string{demo: "DEMO", shop: "SHOP"}, roles: map[string][]model.ProjectRole{
		"both": {{ProjectID: shop, Role: model.RoleReviews}, {ProjectID: demo, Role: model.RoleTasks}},
		"lost": {{ProjectID: gone, Role: model.RoleTasks}},
	}}
	b := &service.SessionBoard{List: fixedSessions{rows: []model.SessionRow{row("both"), row("lost"), row("none")}}, Roles: r, Keys: r}
	ctx := tenant.Set(context.Background(), "alice")
	for key, want := range map[string]model.Role{"DEMO": model.RoleTasks, "SHOP": model.RoleReviews} {
		got, err := b.Board(ctx, key)
		require.NoError(t, err)
		require.Len(t, got.Rows, 1, key)
		assert.Equal(t, "both", got.Rows[0].SessionID)
		assert.Equal(t, want, got.Rows[0].RoleIn(key))
	}
	all, err := b.Board(ctx, "")
	require.NoError(t, err)
	require.Len(t, all.Rows, 3)
	one, _, err := b.Session(ctx, "both")
	require.NoError(t, err)
	require.Len(t, one.Roles, 2)
	assert.Equal(t, []string{"DEMO", "SHOP"}, []string{one.Roles[0].Key, one.Roles[1].Key})
}
