package feedback

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/tenant"
)

// HERO-320: a report sent over MCP and a developer's reply reach open
// feedback pages: the sender's account, and the replying developer's own
// account when that is another one. An unknown id notifies nobody.
func TestService_NotifiesOpenPages(t *testing.T) {
	svc := New(testSession(t))
	ctx := context.Background()
	require.NoError(t, svc.EnsureIndexes(ctx))
	var got []string
	svc.SetNotifier(func(tid string) { got = append(got, tid) })

	it, err := svc.Send(agentCtx("tenant-n"), Input{Kind: "bug", Title: "sheet does not refresh"})
	require.NoError(t, err)
	assert.Equal(t, []string{"tenant-n"}, got)

	got = nil
	require.NoError(t, svc.Reply(tenant.Set(ctx, "tenant-dev"), it.ID.Hex(), StatusFixed, "fixed", "dev"))
	assert.Equal(t, []string{"tenant-n", "tenant-dev"}, got)

	got = nil
	require.NoError(t, svc.Reply(tenant.Set(ctx, "tenant-n"), it.ID.Hex(), StatusOpen, "", "dev"))
	assert.Equal(t, []string{"tenant-n"}, got, "the same account once")

	got = nil
	require.ErrorIs(t, svc.Reply(ctx, "65f1a2b3c4d5e6f708192a3b", StatusOpen, "", "dev"), ErrNotFound)
	assert.Empty(t, got)
}
