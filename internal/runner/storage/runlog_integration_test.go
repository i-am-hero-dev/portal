//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func TestRunLogStorage_KeepsOnlyTheTail_AtomicallyAndByCharacter(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_run_log")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	logs := storage.NewRunLogStorage(ses)
	ctx := context.Background()
	require.NoError(t, logs.EnsureIndexes(ctx))
	run, task, now := bson.NewObjectID(), bson.NewObjectID(), time.Now().UTC()

	_, err = logs.Get(ctx, "t", run)
	require.ErrorIs(t, err, runner.ErrNoRunLog)

	// A chunk that starts with "$" is text, not a field path.
	require.NoError(t, logs.Append(ctx, "t", run, task, "$text and $$all\n", false, now))
	require.NoError(t, logs.Append(ctx, "t", run, task, "second\n", false, now))
	l, err := logs.Get(ctx, "t", run)
	require.NoError(t, err)
	require.Equal(t, "$text and $$all\nsecond\n", l.Text)
	require.Equal(t, task, l.TaskID)
	require.Equal(t, now.Add(model.LogTTL).Truncate(time.Millisecond), l.ExpiresAt.UTC())

	// Over the cap only the end stays; multi-byte characters are not cut in half.
	chunk := strings.Repeat("é", 10000) // 2 bytes each
	for range 5 {
		require.NoError(t, logs.Append(ctx, "t", run, task, chunk+"\n", false, now))
	}
	require.NoError(t, logs.Append(ctx, "t", run, task, "THE END", false, now))
	l, err = logs.Get(ctx, "t", run)
	require.NoError(t, err)
	require.Equal(t, model.LogKeepRunes, utf8.RuneCountInString(l.Text), "exactly the cap, counted in characters")
	require.True(t, strings.HasSuffix(l.Text, "é\nTHE END"))
	require.True(t, utf8.ValidString(l.Text))
	require.Greater(t, l.Total, int64(model.LogKeepRunes), "the total says output was cut")

	// replace sets the tail (a terminal snapshot).
	require.NoError(t, logs.Append(ctx, "t", run, task, "screen 1", true, now))
	l, err = logs.Get(ctx, "t", run)
	require.NoError(t, err)
	require.Equal(t, "screen 1", l.Text)
	require.Equal(t, int64(8), l.Total)

	// Tenant scoping: another tenant sees nothing, and cannot write into it.
	_, err = logs.Get(ctx, "other", run)
	require.ErrorIs(t, err, runner.ErrNoRunLog)
	require.Error(t, logs.Append(ctx, "other", run, task, "x", false, now), "the id exists under another tenant: the upsert collides")
}
