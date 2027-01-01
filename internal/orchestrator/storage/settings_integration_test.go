//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// stored turns the orchestrator of the project on and returns the store and what it keeps.
func (r *handRig) stored() (*storage.Mongo, func() *model.Settings) {
	store := storage.New(r.ses)
	get := func() *model.Settings {
		r.t.Helper()
		set, err := store.Get(r.ctx, r.project)
		require.NoError(r.t, err)
		return set
	}
	set := get()
	set.On, set.Goal, set.DailyUSD, set.Executors = true, "DEMO-1", 5, 2
	require.NoError(r.t, store.Save(r.ctx, set, &orchestrator.Saving{At: utc.Now(), Change: &model.Change{What: []string{"on"}}}))
	return store, get
}

func TestSettings_OfAnotherTenantAreNotRead(t *testing.T) {
	r := newHand(t)
	store, get := r.stored()
	assert.True(t, get().On)
	other, err := store.Get(tenant.Set(context.Background(), r.tenant+"-bob"), r.project)
	require.NoError(t, err)
	assert.False(t, other.On)
}

func TestSave_NeverWritesOverANewerSave(t *testing.T) {
	r := newHand(t)
	store, get := r.stored()
	old := get()
	lower := *old
	lower.DailyUSD = 1
	require.NoError(t, store.Save(r.ctx, &lower, &orchestrator.Saving{}))
	late := *old
	late.Executors = 7
	require.ErrorIs(t, store.Save(r.ctx, &late, &orchestrator.Saving{Paused: true}), orchestrator.ErrChanged)
	assert.InDelta(t, 1, get().DailyUSD, 1e-9)

	// No record yet: only the first of two is stored.
	first := model.NewSettings(bson.NewObjectID())
	first.Executors = 3
	require.NoError(t, store.Save(r.ctx, first, &orchestrator.Saving{Paused: true}))
	require.ErrorIs(t, store.Save(r.ctx, first, &orchestrator.Saving{Paused: true}), orchestrator.ErrChanged)
}

// The owner pauses, or resumes, in the same millisecond in which a key or
// another page saves what it read before. The time cannot tell the two apart.
func TestSave_NeverUndoesAPauseOfTheSameMillisecond(t *testing.T) {
	for name, counted := range map[string]bool{"counted": true, "from before the version": false} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			store, get := r.stored()
			col := r.ses.Collection("orchestrator_settings")
			if !counted {
				_, err := col.UpdateMany(r.ctx, bson.M{"tenantID": r.tenant}, bson.M{"$unset": bson.M{"version": ""}})
				require.NoError(t, err)
			}
			old := get()
			require.NoError(t, store.SetPaused(r.ctx, old, true, &model.Change{What: []string{"paused"}}))
			_, err := col.UpdateMany(r.ctx, bson.M{"tenantID": r.tenant}, bson.M{"$set": bson.M{"updatedAt": old.UpdatedAt}})
			require.NoError(t, err)

			late := *old
			late.Executors = 7
			change := &model.Change{At: old.UpdatedAt, What: []string{"live executors 2 → 7"}}
			for _, how := range []orchestrator.Saving{{Paused: true, Change: change}, {Change: change}} {
				require.ErrorIs(t, store.Save(r.ctx, &late, &how), orchestrator.ErrChanged)
			}
			require.ErrorIs(t, store.SetPaused(r.ctx, old, false, change), orchestrator.ErrChanged)
			now := get()
			assert.True(t, now.Paused)
			assert.Equal(t, 2, now.Executors)
			require.Len(t, now.Changes, 2)
			assert.Equal(t, []string{"paused"}, now.Changes[1].What, "nothing of the late ones is in the log")
		})
	}
}

// A pause is never lost to saves made at the same time, and the log has exactly
// what was stored.
func TestSetPaused_AmongOtherSaves(t *testing.T) {
	r := newHand(t)
	store, get := r.stored()
	var wg sync.WaitGroup
	var saved sync.Map
	for i := range 3 {
		wg.Go(func() {
			set, err := store.Get(r.ctx, r.project)
			if !assert.NoError(t, err) {
				return
			}
			set.Heartbeat = 100 + i
			err = store.Save(r.ctx, set, &orchestrator.Saving{Change: &model.Change{What: []string{fmt.Sprint(i)}}})
			if err == nil {
				saved.Store(i, true)
				return
			}
			assert.ErrorIs(t, err, orchestrator.ErrChanged)
		})
	}
	wg.Go(func() {
		var err error = orchestrator.ErrChanged
		for range 5 {
			old, gerr := store.Get(r.ctx, r.project)
			if !assert.NoError(t, gerr) {
				return
			}
			if err = store.SetPaused(r.ctx, old, true, &model.Change{What: []string{"paused"}}); err == nil {
				break
			}
		}
		assert.NoError(t, err)
	})
	wg.Wait()
	n := 0
	saved.Range(func(any, any) bool { n++; return true })
	set := get()
	assert.True(t, set.Paused)
	require.Len(t, set.Changes, 2+n)
	assert.Equal(t, int64(len(set.Changes)), set.Version)
}

// The list of changes stays short: the oldest ones leave it.
func TestSettings_TheChangesAreCut(t *testing.T) {
	r := newHand(t)
	store, get := r.stored()
	for i := range model.MaxChanges {
		require.NoError(t, store.Save(r.ctx, get(), &orchestrator.Saving{Change: &model.Change{What: []string{fmt.Sprint(i)}}}))
	}
	changes := get().Changes
	require.Len(t, changes, model.MaxChanges)
	assert.Equal(t, []string{"0"}, changes[0].What)
	require.NoError(t, store.SetPaused(r.ctx, get(), true, &model.Change{What: []string{"paused"}}))
	assert.Len(t, get().Changes, model.MaxChanges)
}

// A notice is marked for the limit it was about, and a new limit is told anew.
func TestMarkTold_OfTheLimitThatIsSet(t *testing.T) {
	r := newHand(t)
	store, get := r.stored()
	day := "2026-03-10"
	require.NoError(t, store.MarkTold(r.ctx, r.project, model.NoticeStopped, day, utc.Now()))
	assert.Empty(t, get().ToldDay, "the limit is another one")
	require.NoError(t, store.MarkTold(r.ctx, r.project, model.NoticeStopped, day, get().LimitSince[model.NoticeStopped]))
	assert.Equal(t, day, get().ToldDay)

	at := utc.Now().Truncate(1e6)
	require.NoError(t, store.Save(r.ctx, get(), &orchestrator.Saving{At: at, TellAgain: []model.Notice{model.NoticeStopped}}))
	assert.Empty(t, get().ToldDay)
	require.NoError(t, store.MarkTold(r.ctx, r.project, model.NoticeStopped, day, get().LimitSince[model.NoticeStopped]))
	assert.Equal(t, day, get().ToldDay)
}
