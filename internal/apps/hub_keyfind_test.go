package apps

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tenants"
	"iamhero.dev/pkg/tenant"
)

type fakeChoices struct {
	tenants.Service
	list []tenants.Choice
}

func (f fakeChoices) Choices(context.Context, string) ([]tenants.Choice, error) { return f.list, nil }

// fakeTasks answers GetByKey from the tenant in the context only, the way
// storage does.
type fakeTasks struct {
	task.Service
	byTenant map[string]map[string]*taskmodel.Task
}

func (f fakeTasks) GetByKey(ctx context.Context, key string) (*taskmodel.Task, error) {
	if t, ok := f.byTenant[tenant.MustGet(ctx)][key]; ok {
		return t, nil
	}
	return nil, task.ErrTaskNotFound
}

type fakeProjects struct {
	project.Service
	byTenant map[string][]*projectmodel.Project
}

func (f fakeProjects) List(ctx context.Context) ([]*projectmodel.Project, error) {
	return f.byTenant[tenant.MustGet(ctx)], nil
}

// Only the tenants the person is listed in are asked: a task of a tenant
// outside the list is never found, even though the fake would answer for it.
func TestKeyFinder_SearchesOnlyTheirTenants(t *testing.T) {
	mine := &taskmodel.Task{ID: bson.NewObjectID(), Title: "mine"}
	theirs := &taskmodel.Task{ID: bson.NewObjectID(), Title: "theirs"}
	f := newKeyFinder(
		fakeChoices{list: []tenants.Choice{{ID: "alice", Personal: true}, {ID: "s1", Name: "Team"}}},
		fakeTasks{byTenant: map[string]map[string]*taskmodel.Task{"s1": {"HERO-1": mine}, "other": {"HERO-1": theirs, "HERO-2": theirs}}},
		fakeProjects{},
	)
	hits, err := f.FindTask(context.Background(), "alice", "HERO-1")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	assert.Equal(t, "s1", hits[0].TenantID)
	assert.Equal(t, "Team", hits[0].TenantName)
	assert.Equal(t, mine.ID.Hex(), hits[0].TaskID)

	hits, err = f.FindTask(context.Background(), "alice", "HERO-2")
	require.NoError(t, err)
	assert.Empty(t, hits, "a key only in a tenant outside the list is not found")
}

func TestKeyFinder_ProjectKeyElsewhere_SkipsTheCurrentTenant(t *testing.T) {
	f := newKeyFinder(
		fakeChoices{list: []tenants.Choice{{ID: "alice", Personal: true}, {ID: "s1", Name: "Team"}}},
		fakeTasks{},
		fakeProjects{byTenant: map[string][]*projectmodel.Project{"alice": {{Key: "HERO"}}, "s1": {{Key: "OTHER"}}}},
	)
	ctx := tenant.Set(context.Background(), "alice")
	dup, err := f.ProjectKeyElsewhere(ctx, "alice", "HERO")
	require.NoError(t, err)
	assert.False(t, dup, "its own tenant is not 'elsewhere'")

	dup, err = f.ProjectKeyElsewhere(tenant.Set(context.Background(), "s1"), "alice", "HERO")
	require.NoError(t, err)
	assert.True(t, dup)
}
