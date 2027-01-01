//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/service"
	"iamhero.dev/internal/wal/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/tenant"
)

func TestAppend_AKeyWhoseWriteFailedOrLostItsAnswer(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	require.NoError(t, storage.New(ses).EnsureIndexes(context.Background()))
	entries := ses.Collection("wal_entries")
	db, pub := faults.NewMongo(t, dockermongo.SharedURI(t), entries.Database().Name()), &counter{}
	store := storage.New(db.Session())
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	svc, err := service.New(service.Config{Storage: store, Projects: anyProject{}, Publisher: pub, Clock: func() time.Time { return at }})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "alice")
	add := func(body string) error {
		_, err := svc.Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Title: "report", Body: body, Key: "k"})
		return err
	}
	stored := func() []string {
		all, err := store.Find(ctx, &wal.Filter{ProjectKey: "DEMO", Limit: 10})
		require.NoError(t, err)
		out := []string{}
		for i := range all {
			out = append(out, all[i].Body)
		}
		return out
	}

	db.Fail(entries.Name(), 1)
	require.ErrorIs(t, add("first"), faults.ErrInjected)
	assert.Empty(t, stored())
	db.LoseAnswer(entries.Name(), 1)
	require.Error(t, add("second"))
	require.NoError(t, add("third"))
	assert.Equal(t, []string{"second"}, stored(), "the one whose answer was lost, once")
	assert.Zero(t, pub.n.Load(), "the page catches up on its next refresh")
}
