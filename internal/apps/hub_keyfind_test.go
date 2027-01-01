package apps

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tenants"
	tenantmocks "iamhero.dev/internal/tenants/mocks"
	"iamhero.dev/pkg/tenant"
)

// aliceTenants is alice's own tenant and one shared one, as the registry lists them.
func aliceTenants(t *testing.T) *tenantmocks.Service {
	t.Helper()
	m := tenantmocks.NewService(t)
	m.EXPECT().Choices(mock.Anything, "alice").Return([]tenants.Choice{{ID: "alice", Personal: true}, {ID: "s1", Name: "Team"}}, nil)
	return m
}

// Only the tenants the person is listed in are asked: a task of a tenant
// outside the list is never asked for.
func TestKeyFinder_SearchesOnlyTheirTenants(t *testing.T) {
	mine := &taskmodel.Task{ID: bson.NewObjectID(), Title: "mine"}
	// Each tenant is asked under its own context; a task of one outside the list is never asked for.
	tasks := taskmocks.NewService(t)
	tasks.EXPECT().GetByKey(inTenant("s1"), "HERO-1").Return(mine, nil).Once()
	tasks.EXPECT().GetByKey(inTenant("alice"), "HERO-1").Return(nil, task.ErrTaskNotFound).Once()
	tasks.EXPECT().GetByKey(inTenant("s1"), "HERO-2").Return(nil, task.ErrTaskNotFound).Once()
	tasks.EXPECT().GetByKey(inTenant("alice"), "HERO-2").Return(nil, task.ErrTaskNotFound).Once()
	f := newKeyFinder(aliceTenants(t), tasks, projectmocks.NewService(t))

	hits, err := f.FindTask(context.Background(), "alice", "HERO-1")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "s1", hits[0].TenantID)
	assert.Equal(t, "Team", hits[0].TenantName)
	assert.Equal(t, mine.ID.Hex(), hits[0].TaskID)

	hits, err = f.FindTask(context.Background(), "alice", "HERO-2")
	require.NoError(t, err)
	assert.Empty(t, hits, "a key that no listed tenant has is not found")
}

func TestKeyFinder_ProjectKeyElsewhere_SkipsTheCurrentTenant(t *testing.T) {
	projects := projectmocks.NewService(t)
	projects.EXPECT().List(inTenant("alice")).Return([]*projectmodel.Project{{Key: "HERO"}}, nil).Once()
	projects.EXPECT().List(inTenant("s1")).Return([]*projectmodel.Project{{Key: "OTHER"}}, nil).Once()
	f := newKeyFinder(aliceTenants(t), taskmocks.NewService(t), projects)
	ctx := tenant.Set(context.Background(), "alice")
	dup, err := f.ProjectKeyElsewhere(ctx, "alice", "HERO")
	require.NoError(t, err)
	assert.False(t, dup, "its own tenant is not 'elsewhere'")

	dup, err = f.ProjectKeyElsewhere(tenant.Set(context.Background(), "s1"), "alice", "HERO")
	require.NoError(t, err)
	assert.True(t, dup)
}
