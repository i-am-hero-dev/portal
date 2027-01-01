package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// What an agent may do on one's machine without asking is one's own choice,
// also in a shared project: no other member turns it on, off or sees it.
func TestRunDefaults_SharedProjectPermissionsAreEveryonesOwn(t *testing.T) {
	demo := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	book := newDefaultBook(t)
	d := service.NewRunDefaults(book.store, oneProject(t, demo), nil, ownRunners(t, nil))
	var audited []string
	audit := svcmocks.NewAuditor(t)
	audit.EXPECT().Insert(mock.Anything, mock.Anything).Run(func(_ context.Context, a *auditmodel.Audit) { audited = append(audited, a.UserID) })
	d.SetAudit(audit)
	as := func(who string) context.Context {
		return actor.WithPerson(tenant.Set(context.Background(), "team"), who)
	}
	set := func(who string, danger bool, rules, repoMode string) {
		t.Helper()
		in := &service.DefaultsInput{ProjectKey: "DEMO", Mode: repoMode, ApprovalRules: rules}
		if danger {
			in.Danger.Value = model.DangerOn
		}
		require.NoError(t, d.Set(as(who), in))
	}
	danger := func(who string) bool {
		t.Helper()
		on, err := d.DangerDefault(as(who), demo.ID)
		require.NoError(t, err)
		return on
	}
	row := func(who string) *model.RunDefault {
		t.Helper()
		r, err := d.ForProject(as(who), demo.ID)
		require.NoError(t, err)
		require.NotNil(t, r)
		return r
	}

	set("bob", true, "allow Bash(ls*)", "")
	require.True(t, danger("bob"))
	require.False(t, danger("alice"), "bob's danger mode is not alice's")
	require.Empty(t, row("alice").ApprovalRules)
	list, err := d.List(as("alice"))
	require.NoError(t, err)
	require.Empty(t, list, "nothing in the row is hers or shared")

	set("alice", false, "deny Bash(rm *)", model.ModeAuto)
	require.True(t, danger("bob"))
	require.Equal(t, []string{"allow Bash(ls*)"}, row("bob").ApprovalRules)
	require.Equal(t, []string{"deny Bash(rm *)"}, row("alice").ApprovalRules)
	require.Equal(t, model.ModeAuto, row("bob").Mode, "the mode is shared")
	require.Equal(t, []string{"bob"}, audited, "alice's save changed no danger mode")

	require.NoError(t, d.Clear(as("bob"), "DEMO", model.DangerChoice{}))
	require.False(t, danger("bob"))
	require.Equal(t, []string{"deny Bash(rm *)"}, row("alice").ApprovalRules, "her deny rule survives bob's Remove")
	require.Empty(t, row("alice").Mode)
	require.NoError(t, d.Clear(as("alice"), "DEMO", model.DangerChoice{}))
	require.Empty(t, book.rows)

	// alice switches between the read and the write of bob's save: his save never
	// brings back what she just turned off, nor loses what she turned on.
	for i := range 4 {
		set("bob", false, "", model.ModeTest)
		book.afterRead = func() { set("alice", i%2 == 0, "", model.ModeAuto) }
		set("bob", false, "allow Bash(ls*)", model.ModeAuto)
		require.Equal(t, i%2 == 0, danger("alice"))
		require.False(t, danger("bob"))
		require.Equal(t, []string{"allow Bash(ls*)"}, row("bob").ApprovalRules, "bob's save went through")
	}
}

// Old rows have no revision and no members: they are the tenant's person's and
// can be saved over and removed.
func TestRunDefaults_RowFromBeforeSharedTenants(t *testing.T) {
	demo := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	book := newDefaultBook(t)
	d := service.NewRunDefaults(book.store, oneProject(t, demo), nil, ownRunners(t, nil))
	ctx := actor.WithPerson(tenant.Set(context.Background(), "alice"), "alice")
	old := &model.RunDefault{TenantID: "alice", ProjectID: demo.ID, ProjectKey: "DEMO", Danger: true, ApprovalRules: []string{"allow Read"}}
	book.rows[demo.ID] = deepCopy(t, old)
	on, err := d.DangerDefault(ctx, demo.ID)
	require.NoError(t, err)
	require.True(t, on)
	require.NoError(t, d.Set(ctx, &service.DefaultsInput{ProjectKey: "DEMO", ApprovalRules: "allow Read"}))
	row := book.rows[demo.ID]
	require.False(t, row.Danger)
	require.Equal(t, []string{"allow Read"}, row.ApprovalRules)
	require.Empty(t, row.Members)

	book.rows[demo.ID] = deepCopy(t, old)
	require.NoError(t, d.Clear(ctx, "DEMO", model.DangerChoice{}))
	require.Empty(t, book.rows)
}
