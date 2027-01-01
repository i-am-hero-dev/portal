//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Other members' keys of this tenant only, and never the hub's own; "revoke
// unused" touches the person's keys only.
func TestMembersKeys_OfThisTenantOnly(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("token_members")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))

	old, now := utc.Now().Add(-90*24*time.Hour), utc.Now()
	rows := map[string]*model.Token{
		"alices":    {TenantID: "team", UserID: "alice", CreatedAt: old},
		"bobs":      {TenantID: "team", UserID: "bob", CreatedAt: old},
		"laptop":    {TenantID: "team", UserID: "bob", Purpose: apitoken.PurposeComputer, CreatedAt: now},
		"assistant": {TenantID: "team", UserID: "bob", Purpose: apitoken.PurposeAssistant, CreatedAt: now},
		"run":       {TenantID: "team", UserID: "bob", RunID: "r1", CreatedAt: now},
		"revoked":   {TenantID: "team", UserID: "bob", RevokedAt: &now, CreatedAt: now},
		"elsewhere": {TenantID: "bob", UserID: "bob", CreatedAt: old},
	}
	alice := actor.WithOwner(tenant.Set(context.Background(), "team"), "alice")
	for name, r := range rows {
		r.Hash, r.Name = name, name
		require.NoError(t, store.Create(alice, r))
	}
	names := func() []string {
		list, ferr := store.FindActiveOfOthers(alice, "alice")
		require.NoError(t, ferr)
		out := make([]string, 0, len(list))
		for _, k := range list {
			out = append(out, k.Name)
		}
		return out
	}
	n, err := store.RevokeStale(alice, now.Add(-apitoken.StaleAfter), now)
	require.NoError(t, err)
	require.Equal(t, 1, n, "alice's own only")
	require.ElementsMatch(t, []string{"bobs", "laptop"}, names())
	for _, name := range []string{"alices", "assistant", "run", "revoked", "elsewhere"} {
		require.ErrorIs(t, store.RevokeOfOther(alice, rows[name].ID, "alice", now), apitoken.ErrTokenNotFound, name)
	}
	// A revoked token of any kind is told from an active one, and only to its person
	// in its tenant.
	bob := actor.WithOwner(tenant.Set(context.Background(), "team"), "bob")
	require.NoError(t, store.Revoke(bob, rows["run"].ID, now))
	for name, want := range map[string]bool{"revoked": true, "run": true, "bobs": false, "elsewhere": false} {
		got, rerr := store.IsRevoked(bob, rows[name].ID)
		require.NoError(t, rerr)
		require.Equal(t, want, got, name)
	}
	for _, other := range []context.Context{alice, actor.WithOwner(tenant.Set(context.Background(), "bob"), "bob")} {
		got, rerr := store.IsRevoked(other, rows["revoked"].ID)
		require.NoError(t, rerr)
		require.False(t, got)
	}
	// The same question about another member's key: an active one, one of another
	// tenant and the hub's own are not called revoked.
	for name, want := range map[string]bool{"revoked": true, "bobs": false, "elsewhere": false, "run": false, "alices": false} {
		got, rerr := store.IsRevokedOfOther(alice, rows[name].ID, "alice")
		require.NoError(t, rerr)
		require.Equal(t, want, got, name)
	}
	got, err := store.IsRevokedOfOther(tenant.Set(context.Background(), "other"), rows["revoked"].ID, "alice")
	require.NoError(t, err)
	require.False(t, got, "revoked, but in another tenant")
	require.NoError(t, store.RevokeOfOther(alice, rows["laptop"].ID, "alice", now))
	require.Equal(t, []string{"bobs"}, names())
}
