//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/feedback"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// A report sent over MCP and a developer's reply reach open
// feedback pages: the sender's account, and the replying developer's own
// account when that is another one. An unknown id notifies nobody.
func TestService_NotifiesOpenPages(t *testing.T) {
	svc := feedback.New(dockermongo.PackageDatabase(t))
	ctx, sender, dev := context.Background(), bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
	require.NoError(t, svc.EnsureIndexes(ctx))
	var got []string
	svc.SetNotifier(func(tid string) { got = append(got, tid) })

	it, err := svc.Send(agentCtx(sender), feedback.Input{Kind: "bug", Title: "sheet does not refresh"})
	require.NoError(t, err)
	assert.Equal(t, []string{sender}, got)

	got = nil
	require.NoError(t, svc.Reply(tenant.Set(ctx, dev), it.ID.Hex(), feedback.StatusFixed, "fixed", "dev"))
	assert.Equal(t, []string{sender, dev}, got)

	got = nil
	require.NoError(t, svc.Reply(tenant.Set(ctx, sender), it.ID.Hex(), feedback.StatusOpen, "", "dev"))
	assert.Equal(t, []string{sender}, got, "the same account once")

	got = nil
	require.ErrorIs(t, svc.Reply(ctx, "65f1a2b3c4d5e6f708192a3b", feedback.StatusOpen, "", "dev"), feedback.ErrNotFound)
	assert.Empty(t, got)
}
