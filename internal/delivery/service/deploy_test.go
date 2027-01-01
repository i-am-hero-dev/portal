package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

func sha(c string) string { return strings.Repeat(c, 40) }

func TestService_Deploy(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	merged := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "HERO-99"}
	merged.AddCommit(&model.Commit{SHA: sha("a"), OnDefault: true})
	other := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "HERO-1"}
	other.AddCommit(&model.Commit{SHA: sha("c")})
	store := memStore{}
	require.NoError(t, store.Save(ctx, merged))
	require.NoError(t, store.Save(ctx, other))
	require.NoError(t, store.Save(tenant.Set(context.Background(), "u2"), &model.Delivery{
		TaskID: bson.NewObjectID(), TaskKey: "X-1",
		Commits: []model.Commit{{SHA: sha("a")}},
	}))
	svc, err := New(Config{Storage: store, Routes: routes{}, Tasks: tasks{}, Installs: installs{}, Logger: zap.NewNop()})
	require.NoError(t, err)

	res, err := svc.Deploy(ctx, delivery.Deploy{Env: "Production", SHA: sha("b"), Commits: []string{sha("b"), sha("a")}})
	require.NoError(t, err)
	assert.Equal(t, []string{"HERO-99"}, res.Tasks, "only the tenant's task with a released commit")
	d, err := store.Find(ctx, merged.TaskID)
	require.NoError(t, err)
	assert.Equal(t, model.StageDeployed, d.Stage())
	assert.Equal(t, "production", d.Deploys[0].Env)

	_, err = svc.Deploy(ctx, delivery.Deploy{Env: "prod", SHA: "abc"})
	require.Error(t, err, "short head sha")
	_, err = svc.Deploy(ctx, delivery.Deploy{Env: "a b", SHA: sha("b")})
	require.Error(t, err, "bad env")
	_, err = svc.Deploy(ctx, delivery.Deploy{Env: "prod", SHA: sha("b"), Commits: []string{"$where"}})
	require.Error(t, err, "bad commit")
}

// A repeated marker run for the same release must not move "live since".
func TestService_Deploy_SameReleaseKeepsFirstTime(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	rec := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "HERO-99"}
	rec.AddCommit(&model.Commit{SHA: sha("a"), OnDefault: true})
	store := memStore{}
	require.NoError(t, store.Save(ctx, rec))
	first := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	now := first
	svc, err := New(Config{Storage: store, Routes: routes{}, Tasks: tasks{}, Installs: installs{}, Logger: zap.NewNop(), Clock: func() time.Time { return now }})
	require.NoError(t, err)

	in := delivery.Deploy{Env: "production", SHA: sha("b"), Commits: []string{sha("a")}}
	_, err = svc.Deploy(ctx, in)
	require.NoError(t, err)
	now = first.Add(time.Hour)
	res, err := svc.Deploy(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, []string{"HERO-99"}, res.Tasks, "still reported as part of the release")
	d, err := store.Find(ctx, rec.TaskID)
	require.NoError(t, err)
	assert.Equal(t, first, d.Deploys[0].At)
}

// An area-limited token marks and lists only tasks of projects in its areas (HERO-264).
func TestService_Deploy_RespectsAreaScope(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	inArea, outArea := bson.NewObjectID(), bson.NewObjectID()
	store := memStore{}
	for key, proj := range map[string]bson.ObjectID{"HERO-1": inArea, "SECRET-1": outArea} {
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: proj}
		d.AddCommit(&model.Commit{SHA: sha("a"), OnDefault: true})
		require.NoError(t, store.Save(ctx, d))
	}
	svc, err := New(Config{Storage: store, Routes: routes{}, Tasks: tasks{}, Installs: installs{}, Logger: zap.NewNop()})
	require.NoError(t, err)

	scoped := areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{inArea}})
	res, err := svc.Deploy(scoped, delivery.Deploy{Env: "production", SHA: sha("b"), Commits: []string{sha("a")}})
	require.NoError(t, err)
	assert.Equal(t, []string{"HERO-1"}, res.Tasks)

	_, err = svc.Undeployed(scoped, outArea, "production")
	require.Error(t, err)

	// The out-of-area record was not marked: an unrestricted release still marks it.
	res, err = svc.Deploy(ctx, delivery.Deploy{Env: "production", SHA: sha("b"), Commits: []string{sha("a")}})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"HERO-1", "SECRET-1"}, res.Tasks)
}

// recPublisher keeps what the service published.
type recPublisher struct{ got []*evmodel.Event }

func (p *recPublisher) Publish(_ context.Context, e *evmodel.Event) error {
	p.got = append(p.got, e)
	return nil
}
func (p *recPublisher) Close() error { return nil }

// A deploy marker changes the record, so open task pages are told which
// task's Delivery line to redraw, in the tenant that owns it.
func TestService_Deploy_AnnouncesTheChange(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	rec := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "HERO-99"}
	rec.AddCommit(&model.Commit{SHA: sha("a"), OnDefault: true})
	store := memStore{}
	require.NoError(t, store.Save(ctx, rec))
	pub := &recPublisher{}
	svc, err := New(Config{Storage: store, Routes: routes{}, Tasks: tasks{}, Installs: installs{}, Publisher: pub, Logger: zap.NewNop()})
	require.NoError(t, err)

	_, err = svc.Deploy(ctx, delivery.Deploy{Env: "production", SHA: sha("b"), Commits: []string{sha("a")}})
	require.NoError(t, err)

	require.Len(t, pub.got, 1)
	assert.Equal(t, live.DeliveryChangedTopic, pub.got[0].EventType)
	assert.Equal(t, "u1", pub.got[0].TenantID)
	assert.JSONEq(t, `{"taskID":"`+rec.TaskID.Hex()+`","deployed":"true"}`, string(pub.got[0].Data))

	_, err = svc.Deploy(ctx, delivery.Deploy{Env: "production", SHA: sha("b"), Commits: []string{sha("a")}})
	require.NoError(t, err)
	assert.Len(t, pub.got, 1, "the same marker again is no news")
}
