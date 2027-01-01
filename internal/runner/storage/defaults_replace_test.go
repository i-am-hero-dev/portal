//go:build integration

package storage_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// Saves that race each other each replace the row they were made from: the
// changes they see form one chain, so no switch of danger mode goes unseen.
func TestDefaultStorage_RacingSavesSeeEveryChange(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_run_defaults_race")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.NewDefaultStorage(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx, pid := tenant.Set(context.Background(), "alice"), bson.NewObjectID()

	// save tries until its write is made from the stored row, and returns it.
	save := func(danger, remove bool) (*model.RunDefault, error) {
		for {
			old, rerr := store.ForProject(ctx, pid)
			if errors.Is(rerr, storage.ErrNoRunDefault) {
				old, rerr = nil, nil
			}
			if rerr != nil {
				return nil, rerr
			}
			switch {
			case !remove:
				rerr = store.Replace(ctx, &model.RunDefault{TenantID: "alice", ProjectID: pid, ProjectKey: "DEMO", Danger: danger}, old)
			case old != nil:
				rerr = store.Delete(ctx, old)
			}
			if !errors.Is(rerr, storage.ErrDefaultChanged) {
				return old, rerr
			}
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	on, off := 0, 0 // changes to on and to off, as the savers saw them
	for i := range 40 {
		wg.Go(func() {
			danger := i%2 == 0
			old, serr := save(danger, i%4 == 1)
			mu.Lock()
			defer mu.Unlock()
			if serr != nil {
				t.Error(serr)
				return
			}
			was := old != nil && old.Danger
			if danger && !was {
				on++
			}
			if !danger && was {
				off++
			}
		})
	}
	wg.Wait()
	last, err := save(false, true)
	require.NoError(t, err)
	if last != nil && last.Danger {
		off++
	}
	require.Equal(t, on, off, "every switch on is followed by exactly one seen switch off")
}
