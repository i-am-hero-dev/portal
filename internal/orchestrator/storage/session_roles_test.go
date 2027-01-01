//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	event "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestSessionRoles(t *testing.T) {
	ses, tid := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	first, second := bson.NewObjectID(), bson.NewObjectID()
	set := func(tenantID string, project bson.ObjectID, on, paused bool, sessions, reviewers []string) bson.M {
		return bson.M{"tenantID": tenantID, "projectID": project, "on": on, "paused": paused, "sessions": sessions, "reviewers": reviewers}
	}
	_, err := ses.Collection("orchestrator_settings").InsertMany(context.Background(), []any{
		set(tid, first, true, false, []string{"a", "b"}, []string{"c"}),
		set(tid, second, true, true, []string{"d"}, []string{"a"}),
		set(tid, bson.NewObjectID(), false, false, []string{"e"}, nil),
		set("bob", bson.NewObjectID(), true, false, []string{"f"}, nil),
	})
	require.NoError(t, err)
	got, err := storage.New(ses).SessionRoles(tenant.Set(context.Background(), tid))
	require.NoError(t, err)
	in := func(project bson.ObjectID, role event.Role) event.ProjectRole {
		return event.ProjectRole{ProjectID: project, Role: role}
	}
	require.Len(t, got, 4)
	require.ElementsMatch(t, []event.ProjectRole{in(first, event.RoleTasks), in(second, event.RoleReviews)}, got["a"], "each project has its own")
	require.Equal(t, []event.ProjectRole{in(first, event.RoleTasks)}, got["b"])
	require.Equal(t, []event.ProjectRole{in(first, event.RoleReviews)}, got["c"])
	require.Equal(t, []event.ProjectRole{in(second, event.RoleTasks)}, got["d"])
}
