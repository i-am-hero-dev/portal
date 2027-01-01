//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/internal/runner"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestMongoStorage_TenantIsolationRevokeAndTouch(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_runners")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	u1 := tenant.Set(context.Background(), "u1")
	u2 := tenant.Set(context.Background(), "u2")

	r := &model.Runner{TenantID: "u1", Name: "mac", TokenHash: "h1", CreatedAt: utc.Now()}
	require.NoError(t, store.Create(u1, r))
	require.Error(t, store.Create(u1, &model.Runner{TenantID: "u1", TokenHash: "h1"}), "token hash is unique")

	// Folder removals (HERO-178): own tenant only, one entry per path, handed over once.
	require.Error(t, store.RequestRemove(u2, r.ID, model.RemoveRequest{Path: "/p"}, time.Time{}), "another tenant cannot queue")
	require.NoError(t, store.RequestRemove(u1, r.ID, model.RemoveRequest{Path: "/p"}, time.Time{}))
	require.NoError(t, store.RequestRemove(u1, r.ID, model.RemoveRequest{Path: "/p", Discard: true}, time.Time{}))
	q, err := store.TakeRemove(context.Background(), r.ID)
	require.NoError(t, err)
	require.Equal(t, []model.RemoveRequest{{Path: "/p", Discard: true}}, q)
	q, err = store.TakeRemove(context.Background(), r.ID)
	require.NoError(t, err)
	require.Empty(t, q)
	// The request stays on record until the runner has answered it.
	asked, err := store.FindByTenant(u1)
	require.NoError(t, err)
	require.Len(t, asked[0].RemoveAsked, 1)
	first := asked[0].RemoveAsked
	time.Sleep(2 * time.Millisecond) // another time than the first request
	require.NoError(t, store.RequestRemove(u1, r.ID, model.RemoveRequest{Path: "/p"}, utc.Now()))
	require.NoError(t, store.RequestRemove(u1, r.ID, model.RemoveRequest{Path: "$tokenHash"}, time.Time{}))
	require.NoError(t, store.EndRemove(context.Background(), r.ID, first))
	asked, err = store.FindByTenant(u1)
	require.NoError(t, err)
	require.Len(t, asked[0].RemoveAsked, 2, "asked again meanwhile: the old answer does not end it")
	require.Equal(t, "$tokenHash", asked[0].RemoveAsked[1].Path, "a path is data")
	require.NoError(t, store.EndRemove(context.Background(), r.ID, asked[0].RemoveAsked))
	asked, err = store.FindByTenant(u1)
	require.NoError(t, err)
	require.Empty(t, asked[0].RemoveAsked)
	_, err = store.TakeRemove(context.Background(), r.ID)
	require.NoError(t, err)

	// Default login requests: own tenant only, the last one wins, handed over once.
	require.Error(t, store.RequestDefault(u2, r.ID, "work"), "another tenant cannot ask")
	require.NoError(t, store.RequestDefault(u1, r.ID, "work"))
	require.NoError(t, store.RequestDefault(u1, r.ID, "personal"))
	done, err := store.FinishDefault(context.Background(), r.ID, model.DefaultChange{Profile: "work", Applied: true})
	require.NoError(t, err)
	require.False(t, done, "an answer for a profile nobody asked for changes nothing")
	done, err = store.FinishDefault(context.Background(), r.ID, model.DefaultChange{Profile: "personal", Reason: "folder gone"})
	require.NoError(t, err)
	require.True(t, done)
	done, err = store.FinishDefault(context.Background(), r.ID, model.DefaultChange{Profile: "personal"})
	require.NoError(t, err)
	require.False(t, done, "finished once")
	own, err := store.FindByTenant(u1)
	require.NoError(t, err)
	require.Empty(t, own[0].SetDefault)
	require.Equal(t, "folder gone", own[0].DefaultResult.Reason)
	require.NoError(t, store.RequestDefault(u1, r.ID, "work"))
	own, err = store.FindByTenant(u1)
	require.NoError(t, err)
	require.Nil(t, own[0].DefaultResult, "a new request clears the old answer")

	// A person's computer: own tenant only, one at a time, others keep theirs.
	u3 := tenant.Set(context.Background(), "u3")
	lap := &model.Runner{TenantID: "u3", Name: "laptop", TokenHash: "h3", CreatedAt: utc.Now()}
	require.NoError(t, store.Create(u3, lap))
	desk := &model.Runner{TenantID: "u3", Name: "desk", TokenHash: "h2", CreatedAt: utc.Now()}
	require.NoError(t, store.Create(u3, desk))
	require.Error(t, store.SetSeat(u2, lap.ID, "alice"))
	require.NoError(t, store.SetSeat(u3, lap.ID, "alice"))
	require.NoError(t, store.SetSeat(u3, lap.ID, "bob"))
	require.NoError(t, store.SetSeat(u3, desk.ID, "alice"))
	require.Error(t, store.SetSeat(u3, bson.NewObjectID(), "alice"))
	active, err := store.FindActive(u3)
	require.NoError(t, err)
	require.Equal(t, desk.ID, model.SeatOf("alice", active).ID)
	require.Equal(t, lap.ID, model.SeatOf("bob", active).ID)
	require.Nil(t, model.SeatOf("carol", active))

	got, err := store.FindActiveByHash(context.Background(), "h1")
	require.NoError(t, err)
	require.Equal(t, r.ID, got.ID)

	st := &model.Status{Version: "v1", MaxRuns: 2, Doctor: []model.Check{{Name: "disk", Level: model.CheckOK}}}
	require.NoError(t, store.Touch(context.Background(), r.ID, st, utc.Now()))
	list, err := store.FindByTenant(u1)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "v1", list[0].Status.Version)
	require.NotNil(t, list[0].LastSeenAt)
	require.True(t, list[0].Status.Machine.IsZero(), "a hello without a machine stores none")

	// The machine identity is stored with the status and read back whole.
	st.Machine = model.Machine{Computer: "Studio", User: "alice", Model: "Mac Studio", OS: "macOS 15.2"}
	require.NoError(t, store.Touch(context.Background(), r.ID, st, utc.Now()))
	list, err = store.FindByTenant(u1)
	require.NoError(t, err)
	require.Equal(t, st.Machine, list[0].Status.Machine)

	list, err = store.FindByTenant(u2)
	require.NoError(t, err)
	require.Empty(t, list, "other tenant sees nothing")
	require.ErrorIs(t, store.Revoke(u2, r.ID, utc.Now()), runner.ErrNotFound)

	require.NoError(t, store.Revoke(u1, r.ID, utc.Now()))
	_, err = store.FindActiveByHash(context.Background(), "h1")
	require.ErrorIs(t, err, runner.ErrInvalidToken)
	require.ErrorIs(t, store.Touch(context.Background(), r.ID, st, utc.Now()), runner.ErrInvalidToken, "a hello after revoke does not bring it back")
}
