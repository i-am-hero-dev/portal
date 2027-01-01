//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/feedback"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func agentCtx(tid string) context.Context {
	return actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "MCP · Claude Code"})
}

// The developer list spans the tenants, so the test has a database of its own.
func TestService_SendListResolve_PerTenant(t *testing.T) {
	svc := feedback.New(dockermongo.OwnDatabase(t))
	require.NoError(t, svc.EnsureIndexes(context.Background()))

	a, b := agentCtx("tenant-a"), agentCtx("tenant-b")
	it, err := svc.Send(a, feedback.Input{Kind: "missing", Title: "no create_project tool", Tool: "create_task"})
	require.NoError(t, err)
	assert.Equal(t, "MCP · Claude Code", it.Reporter)
	assert.Equal(t, "agent", it.ReporterType)

	_, err = svc.Send(a, feedback.Input{Kind: "nonsense", Title: "x"})
	require.Error(t, err, "unknown kind")
	_, err = svc.Send(a, feedback.Input{Title: " "})
	require.Error(t, err, "title required")

	listB, err := svc.List(b)
	require.NoError(t, err)
	assert.Empty(t, listB, "another tenant sees nothing")

	all, err := svc.ListAll(b)
	require.NoError(t, err)
	assert.NotEmpty(t, all, "the developer list spans accounts")

	require.Error(t, svc.Reply(a, it.ID.Hex(), "bogus", "x", "dev@example.com"), "unknown status")
	require.NoError(t, svc.Reply(b, it.ID.Hex(), feedback.StatusFixed, "added create_project", "dev@example.com"))
	listA, err := svc.List(a)
	require.NoError(t, err)
	require.Len(t, listA, 1)
	assert.Equal(t, feedback.StatusFixed, listA[0].State())
	assert.Equal(t, "added create_project", listA[0].Reply)
	assert.True(t, listA[0].Closed())
}

// An agent sees only its own reports; legacy reports (no reporterID) are
// matched by the token name.
func TestService_ListMine_OnlyOwnReports(t *testing.T) {
	ses, tid := dockermongo.PackageDatabase(t), bson.NewObjectID().Hex()
	svc := feedback.New(ses)
	work := actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "tok-work", Type: actor.TypeAgent, Name: "work claude"})
	home := actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "tok-home", Type: actor.TypeAgent, Name: "home claude"})

	_, err := svc.Send(work, feedback.Input{Title: "work report", TaskKey: "ACME-1"})
	require.NoError(t, err)
	_, err = svc.Send(home, feedback.Input{Title: "home report", TaskKey: "PUMP-3"})
	require.NoError(t, err)
	_, err = ses.Collection("feedback").InsertOne(context.Background(), feedback.Item{TenantID: tid, Kind: feedback.KindBug, Title: "legacy work report", Reporter: "work claude"})
	require.NoError(t, err)

	mine, err := svc.ListMine(work)
	require.NoError(t, err)
	titles := make([]string, 0, len(mine))
	for _, it := range mine {
		titles = append(titles, it.Title)
	}
	assert.ElementsMatch(t, []string{"work report", "legacy work report"}, titles)

	all, err := svc.List(work)
	require.NoError(t, err)
	assert.Len(t, all, 3, "the owner's page still lists everything")
}
