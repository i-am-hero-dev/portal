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

// recorder is a CIRecorder that remembers what it was asked.
type recorder struct {
	tenants []string
	tasks   []bson.ObjectID
}

func (r *recorder) RecordCheckRun(ctx context.Context, id bson.ObjectID, _ delivery.CheckRun) error { //nolint:gocritic // matches the CIRecorder interface
	r.tenants = append(r.tenants, tenant.MustGet(ctx))
	r.tasks = append(r.tasks, id)
	return nil
}

const ciSHA = "0123456789abcdef0123456789abcdef01234567"

func TestService_CheckRun_GoesToTheTasksThatHoldTheCommit(t *testing.T) {
	proj, other := bson.NewObjectID(), bson.NewObjectID()
	t1 := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", ProjectID: proj}
	t2 := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-2", ProjectID: proj}
	store, rec := memStore{}, &recorder{}
	svc, err := New(Config{
		Storage: store, Logger: zap.NewNop(), Installs: installs{heroInstall: {"u1"}}, CI: rec,
		Routes: routes{{TenantID: "u1", ProjectID: proj, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/tggo/iamhero.dev"}},
		Tasks:  tasks{"u1/HERO-1": t1, "u1/HERO-2": t2},
	})
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, svc.Push(ctx, delivery.Push{
		Installation: heroInstall, Repo: "tggo/iamhero.dev", Ref: "refs/heads/main", DefaultBranch: "main",
		Commits: []delivery.PushCommit{{SHA: ciSHA, Message: "feat: x (HERO-1)"}, {SHA: "f" + ciSHA[1:], Message: "HERO-2"}},
	}))
	// A record of another project of the tenant holding the same sha is not this route's.
	foreign := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "OTH-1", ProjectID: other, Commits: []model.Commit{{Repo: "tggo/iamhero.dev", SHA: ciSHA}}}
	require.NoError(t, store.Save(tenant.Set(ctx, "u1"), foreign))

	run := delivery.CheckRun{Installation: heroInstall, Repo: "tggo/iamhero.dev", Name: "test", SHA: ciSHA, Conclusion: "success", AppID: GitHubActionsAppID}
	require.NoError(t, svc.CheckRun(ctx, run))
	assert.Equal(t, []bson.ObjectID{t1.ID}, rec.tasks, "only the task that holds the commit")
	assert.Equal(t, []string{"u1"}, rec.tenants, "in the tenant that owns the installation")

	// Another installation, an unknown repo and a commit nobody recorded: nothing.
	rec.tasks = nil
	other1 := run
	other1.Installation = 99
	require.NoError(t, svc.CheckRun(ctx, other1))
	other2 := run
	other2.Repo = "x/y"
	require.NoError(t, svc.CheckRun(ctx, other2))
	other3 := run
	other3.SHA = "1" + ciSHA[1:]
	require.NoError(t, svc.CheckRun(ctx, other3))
	assert.Empty(t, rec.tasks)
}

func TestService_CheckRun_WithoutRecorderIsIgnored(t *testing.T) {
	svc, err := New(Config{Storage: memStore{}, Routes: routes{}, Tasks: tasks{}, Installs: installs{}, Logger: zap.NewNop()})
	require.NoError(t, err)
	require.NoError(t, svc.CheckRun(context.Background(), delivery.CheckRun{Installation: 1, Repo: "a/b", SHA: ciSHA}))
}
