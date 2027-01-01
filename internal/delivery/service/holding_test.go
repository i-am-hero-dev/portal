package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func (m memStore) Holding(ctx context.Context, sha string) ([]model.Delivery, error) {
	return m.WithHead(ctx, sha)
}

// A git_remote rule is not enough; the tenant must own the
// installation that sent the event.
func TestService_Push_OnlyBoundTenants(t *testing.T) {
	mine, theirs := bson.NewObjectID(), bson.NewObjectID()
	tMine := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", ProjectID: mine}
	tTheirs := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", ProjectID: theirs}
	store := memStore{}
	svc, err := New(Config{
		Storage: store, Logger: zap.NewNop(), Installs: installs{heroInstall: {"u1"}},
		Routes: routes{
			{TenantID: "u1", ProjectID: mine, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/alice/portal"},
			{TenantID: "u2", ProjectID: theirs, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/alice/portal"},
		},
		Tasks: tasks{"u1/HERO-1": tMine, "u2/HERO-1": tTheirs},
	})
	require.NoError(t, err)
	push := delivery.Push{
		Installation: heroInstall, Repo: "alice/portal", Ref: "refs/heads/main", DefaultBranch: "main",
		Commits: []delivery.PushCommit{{SHA: "m1", Message: "fix: secret thing (HERO-1)"}},
	}
	require.NoError(t, svc.Push(context.Background(), &push))
	_, err = store.Find(tenant.Set(context.Background(), "u1"), tMine.ID)
	require.NoError(t, err, "the bound tenant gets the record")
	_, err = store.Find(tenant.Set(context.Background(), "u2"), tTheirs.ID)
	require.ErrorIs(t, err, delivery.ErrNotFound, "a tenant that only added the git_remote gets nothing")

	push.Installation = 99 // an installation nobody bound
	require.NoError(t, svc.Push(context.Background(), &push))
	assert.Len(t, store, 1)
}

func (m memStore) HoldingAny(ctx context.Context, shas []string) ([]model.Delivery, error) {
	var out []model.Delivery
	for _, sha := range shas {
		found, err := m.WithHead(ctx, sha)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}
