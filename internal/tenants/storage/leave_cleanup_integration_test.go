//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	tokenstore "iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/ghinstall"
	ghinstallstorage "iamhero.dev/internal/ghinstall/storage"
	projectstore "iamhero.dev/internal/project/storage"
	runnermocks "iamhero.dev/internal/runner/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tenants/leave"
	leavewiring "iamhero.dev/internal/tenants/leave/wiring"
	"iamhero.dev/internal/tenants/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The cleanup as the waiter builds it, over all stores: bob is out of the team, and what
// he has in his own tenant, and what alice has in the team, stays.
func TestCleanup_TakesAPersonOutOfATeam(t *testing.T) {
	st, ses := open(t)
	ctx, log, now := t.Context(), zap.NewNop(), utc.Now().Truncate(time.Millisecond)
	svc, err := service.New(st)
	require.NoError(t, err)
	alice, bobID, project := bson.NewObjectID().Hex(), bson.NewObjectID(), bson.NewObjectID()
	bob := bobID.Hex()
	team, err := svc.CreateShared(ctx, alice, "Team")
	require.NoError(t, err)
	teamID, err := bson.ObjectIDFromHex(team)
	require.NoError(t, err)
	require.NoError(t, st.AddMember(ctx, teamID, bobID, now))

	keys, tasks := tokenstore.NewMongoStorage(ses), taskstore.NewMongoStorage(ses, log)
	machines, runs := runnerstore.NewMongoStorage(ses), runnerstore.NewRunStorage(ses)
	defaults, installs := runnerstore.NewDefaultStorage(ses), ghinstallstorage.New(ses)
	type theirs struct{ tenant, person string }
	all := []theirs{{team, bob}, {team, alice}, {bob, bob}}
	taskOf, runOf := map[theirs]bson.ObjectID{}, map[theirs]bson.ObjectID{}
	for i, w := range all {
		in, hash := tenant.Set(ctx, w.tenant), "hash of "+w.tenant+w.person
		require.NoError(t, keys.Create(in, &tokenmodel.Token{TenantID: w.tenant, UserID: w.person, Name: "agent", Hash: hash, CreatedAt: now}))
		require.NoError(t, machines.Create(in, &runnermodel.Runner{TenantID: w.tenant, OwnerID: w.person, Name: "laptop", TokenHash: hash, CreatedAt: now}))
		tk := &taskmodel.Task{TenantID: w.tenant, ProjectID: project, Key: "DEMO-" + string(rune('1'+i)), Title: "Paint the fence", Status: "in_progress", AssigneeID: &w.person,
			Claim: &taskmodel.Claim{ActorID: "tok-" + w.person, ActorType: string(actor.TypeAgent), OwnerID: w.person, ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}}
		require.NoError(t, tasks.Create(in, tk))
		r := &runnermodel.Run{TenantID: w.tenant, OwnerID: w.person, TaskID: tk.ID, TaskKey: tk.Key, Mode: runnermodel.ModeAuto, State: runnermodel.RunQueued, CreatedAt: now, UpdatedAt: now}
		require.NoError(t, runs.Create(in, r))
		require.NoError(t, installs.Save(in, &ghinstall.Installation{TenantID: w.tenant, OwnerID: w.person, InstallationID: int64(i + 1), AccountLogin: "acme"}))
		taskOf[w], runOf[w] = tk.ID, r.ID
	}
	require.NoError(t, defaults.Put(tenant.Set(ctx, team), &runnermodel.RunDefault{TenantID: team, ProjectID: project, ProjectKey: "DEMO", AutoMerge: true, Members: map[string]runnermodel.OwnDefaults{
		bob: {LendRepos: []string{"acme/app"}, Danger: true}, "carol": {Danger: true},
	}}))

	told := runnermocks.NewWorkflows(t)
	told.EXPECT().Signal(mock.Anything, mock.MatchedBy(func(r *runnermodel.Run) bool { return r.ID == runOf[all[0]] })).Return(nil).Once()
	c, err := leavewiring.Build(ses, told, tasks, projectstore.NewMongoStorage(ses, log), event.NewNoopPublisher(log), log)
	require.NoError(t, err)
	in := leave.Input{TenantID: team, UserID: bob}
	require.NoError(t, svc.Leave(ctx, team, bob))
	require.NoError(t, c.Clean(ctx, in))
	require.NoError(t, c.Clean(ctx, in), "a repeat finds nothing to do")

	for i, w := range all {
		stays, in := i > 0, tenant.Set(ctx, w.tenant)
		key, kerr := keys.FindActiveByHash(ctx, "hash of "+w.tenant+w.person)
		assert.Equal(t, stays, kerr == nil && key != nil, "the key of %v", w)
		list, lerr := machines.FindActive(actor.WithOwner(in, w.person))
		require.NoError(t, lerr)
		assert.Equal(t, stays, len(list) == 1, "the computer of %v", w)
		tk, terr := tasks.FindByID(in, taskOf[w])
		require.NoError(t, terr, "the task stays")
		assert.Equal(t, stays, tk.Claim != nil, "the claim of %v", w)
		assert.Equal(t, stays, tk.AssigneeID != nil, "the assignee of %v", w)
		r, rerr := runs.Get(ctx, w.tenant, runOf[w])
		require.NoError(t, rerr)
		assert.Equal(t, stays, r.State == runnermodel.RunQueued, "the run of %v", w)
	}
	require.NoError(t, installs.Save(ctx, &ghinstall.Installation{TenantID: team, OwnerID: alice, InstallationID: 1, AccountLogin: "acme"}), "the account is free for another member")
	row, err := defaults.ForProject(tenant.Set(ctx, team), project)
	require.NoError(t, err)
	assert.Equal(t, map[string]runnermodel.OwnDefaults{"carol": {Danger: true}}, row.Members)
	assert.True(t, row.AutoMerge, "the project's own settings stay")
	assert.False(t, row.Rev.IsZero(), "a save made from the old row is refused")

	require.NoError(t, c.Forget(ctx, in))
	require.NoError(t, st.AddMember(ctx, teamID, bobID, utc.Now()), "bob may come back")
}
