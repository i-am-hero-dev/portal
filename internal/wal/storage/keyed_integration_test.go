//go:build integration

package storage_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/internal/wal/service"
	"iamhero.dev/internal/wal/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type counter struct{ n atomic.Int32 }

func (c *counter) Publish(context.Context, *eventmodel.Event) error { c.n.Add(1); return nil }
func (c *counter) Close() error                                     { return nil }

type anyProject struct{}

func (anyProject) Check(context.Context, string) error { return nil }

func TestAppend_OneKeyAtTheSameMoment(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	store, pub := storage.New(ses), &counter{}
	require.NoError(t, store.EnsureIndexes(context.Background()))
	at := time.Date(2026, 1, 2, 3, 4, 5, 678_912_345, time.UTC) // finer than MongoDB keeps
	svc, err := service.New(service.Config{Storage: store, Projects: anyProject{}, Publisher: pub, Clock: func() time.Time { return at }})
	require.NoError(t, err)
	ctx := tenant.Set(context.Background(), "alice")

	const callers = 8
	got, errs := make([]*model.Entry, callers), make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			<-start
			got[i], errs[i] = svc.Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Title: "report", Body: string(rune('a' + i)), Key: "k"})
		})
	}
	close(start)
	wg.Wait()
	stored, err := store.Find(ctx, &wal.Filter{ProjectKey: "DEMO", Limit: 10})
	require.NoError(t, err)
	require.Len(t, stored, 1)
	for i := range callers {
		require.NoError(t, errs[i])
		assert.Equal(t, stored[0], *got[i])
	}
	assert.EqualValues(t, 1, pub.n.Load())

	for name, c := range map[string]struct{ tenantID, project string }{"another project": {"alice", "SHOP"}, "another tenant": {"bob", "DEMO"}} {
		other, err := svc.Append(tenant.Set(ctx, c.tenantID), &wal.AppendInput{ProjectKey: c.project, Title: "report", Key: "k"})
		require.NoError(t, err, name)
		assert.NotEqual(t, stored[0].ID, other.ID, name)
		again, err := store.ByKey(tenant.Set(ctx, c.tenantID), c.project, "k")
		require.NoError(t, err, name)
		assert.Equal(t, other.ID, again.ID, name)
	}
	assert.EqualValues(t, 3, pub.n.Load())

	_, err = svc.Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Title: "no key"})
	require.NoError(t, err)
	n, err := ses.Collection("wal_entries").CountDocuments(ctx, bson.D{{Key: "importKey", Value: bson.D{{Key: "$exists", Value: false}}}})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "an entry without a key has no such field, or the second one would be refused")

	_, err = store.ByKey(ctx, "DEMO", "K")
	require.Error(t, err)
	var known *errx.Error
	assert.NotErrorAs(t, err, &known, "not for a caller to take for a project that is gone")
}
