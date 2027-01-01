package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/tenant"
)

type checkLog struct{ got []string }

func (l *checkLog) CheckFinished(ctx context.Context, _ bson.ObjectID, run *delivery.CheckRun) error {
	l.got = append(l.got, tenant.MustGet(ctx)+" "+run.Name)
	return errors.New("no database")
}

// Only the tenant that owns the installation is told, only of apps whose word
// counts, also when no task has the commit; a failure there stops nothing.
func TestService_CheckRun_IsKept(t *testing.T) {
	kept := &checkLog{}
	git := func(tenantID string) eventmodel.Route {
		return eventmodel.Route{TenantID: tenantID, ProjectID: bson.NewObjectID(), ProjectKey: "DEMO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/acme/app"}
	}
	svc, err := New(Config{Storage: memStore{}, Logger: zap.NewNop(), Installs: installs{heroInstall: {"u1"}}, Routes: routes{git("u1"), git("u2")}, Tasks: tasks{}})
	require.NoError(t, err)
	svc.SetCheckLog(kept)
	run := delivery.CheckRun{Installation: heroInstall, Repo: "acme/app", Name: "tests", SHA: ciSHA, Conclusion: "failure", AppID: GitHubActionsAppID}
	require.NoError(t, svc.CheckRun(context.Background(), run))
	run.AppID = 7
	require.NoError(t, svc.CheckRun(context.Background(), run))
	assert.Equal(t, []string{"u1 tests"}, kept.got)
}
