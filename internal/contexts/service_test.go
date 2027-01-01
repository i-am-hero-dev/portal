package contexts_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/contexts"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// TestService_Create_RefusesNearCopy: create_context compares words only,
// at once: a description that nearly copies another context is refused with
// that context named; one in other words is stored, marked unchecked until
// the background check by meaning ran (contextreview).
func TestService_Create_RefusesNearCopy(t *testing.T) {
	f := setup(t)
	f.missing("computer")
	f.listed()
	first := f.inserted()
	_, err := f.svc.Create(f.ctx, "computer", computer.Description)
	require.NoError(t, err)
	assert.Equal(t, "computer", first.Name)
	assert.Equal(t, []string{"t1", "t1", "tok", "agent"},
		[]string{first.TenantID, first.UserID, first.CreatedBy, first.CreatedByType})

	f.missing("laptop")
	f.listed(computer)
	_, err = f.svc.Create(f.ctx, "laptop", "work at the computer with dev tools")
	require.ErrorContains(t, err, "computer (")

	f.missing("phone")
	f.listed(computer)
	stored := f.inserted()
	c, err := f.svc.Create(f.ctx, "phone", "calls, away from a desk")
	require.NoError(t, err)
	assert.True(t, c.Unchecked, "the meaning check has not run yet")
	assert.Empty(t, c.Vector, "the request never embeds")
	assert.True(t, stored.Unchecked)
	assert.Empty(t, stored.Vector)

	f.found(computer)
	_, err = f.svc.Create(f.ctx, "computer", "again the same computer")
	require.Error(t, err, "an existing name is a conflict")
	_, err = f.svc.Create(f.ctx, "short", "too short")
	require.Error(t, err)

	f.listed(computer, *stored)
	r, err := f.svc.Rank(f.ctx, "replace the disk in the computer")
	require.NoError(t, err)
	require.Len(t, r, 2)
	assert.Equal(t, "computer", r[0].Name)
}

// TestGate_AgentNeedsExistingContext_PersonRegistersOne covers the set_tag
// gate; the migration bootstrap is in the storage tests.
func TestGate_AgentNeedsExistingContext_PersonRegistersOne(t *testing.T) {
	f := setup(t)
	g := contexts.Gate{Contexts: f.svc}
	task := &taskmodel.Task{Title: "clean the disk"}

	f.found(computer)
	require.NoError(t, g.CheckTag(f.ctx, task, taskmodel.TagPair{Key: "computer"}))
	require.NoError(t, g.CheckTag(f.ctx, task, taskmodel.TagPair{Key: "person", Value: "anna"}), "key:value is not a context")
	f.missing("disk")
	f.listed(computer)
	err := g.CheckTag(f.ctx, task, taskmodel.TagPair{Key: "disk"})
	require.ErrorContains(t, err, "Closest for this task: computer")
	require.ErrorContains(t, err, "create_context")

	person := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "t1", Type: actor.TypeUser})
	f.missing("disk")
	registered := f.inserted()
	require.NoError(t, g.CheckTag(person, task, taskmodel.TagPair{Key: "disk"}))
	assert.Equal(t, "disk", registered.Name, "the owner's tag registers the context")
	assert.True(t, registered.NeedsDescription)
	assert.Equal(t, []string{"t1", "t1", "user"}, []string{registered.TenantID, registered.CreatedBy, registered.CreatedByType})

	// create_context fills in a context that had no description.
	bare := contexts.Context{Name: "gpu-box", NeedsDescription: true}
	f.found(bare)
	f.listed(bare)
	written := f.described()
	c, err := f.svc.Create(f.ctx, "gpu-box", "the home GPU server for local models")
	require.NoError(t, err)
	assert.Equal(t, "the home GPU server for local models", c.Description)
	assert.Equal(t, "the home GPU server for local models", written.Description)
}
