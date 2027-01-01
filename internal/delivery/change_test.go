package delivery_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/utc"
)

// oneRecord stores one record. stale is how many saves find that another writer was faster.
type oneRecord struct {
	delivery.Storage
	rec   model.Delivery
	stale int
}

func (o *oneRecord) Find(context.Context, bson.ObjectID) (*model.Delivery, error) {
	d := o.rec // a copy, as a read from the database is
	d.Commits, d.Deploys, d.States = slices.Clone(d.Commits), slices.Clone(d.Deploys), slices.Clone(d.States)
	return &d, nil
}

func (o *oneRecord) Save(_ context.Context, d *model.Delivery) error {
	if o.stale > 0 {
		o.stale--
		return delivery.ErrStale
	}
	o.rec = *d
	return nil
}

func TestChange_KeepsTheStates(t *testing.T) {
	sha := strings.Repeat("c", 40)
	push := func(d *model.Delivery) bool {
		d.AddCommit(&model.Commit{Repo: "acme/shop", SHA: sha, OnDefault: true, At: time.Unix(1, 0)})
		return true
	}
	deploy := func(d *model.Delivery) bool {
		return d.SetDeploy(model.Deploy{Env: model.EnvProduction, SHA: sha, At: utc.Now()}, map[string]bool{sha: true})
	}
	t.Run("from the push to the deploy, with other writers", func(t *testing.T) {
		st := &oneRecord{stale: 2}
		for _, fn := range []func(*model.Delivery) bool{push, push, deploy} {
			_, _, err := delivery.Change(t.Context(), st, &model.Delivery{}, fn)
			require.NoError(t, err)
			st.stale = 2
		}
		s := st.rec.States
		require.Len(t, s, 2)
		assert.Equal(t, []string{model.CommitWaits, model.CommitIsLive}, []string{s[0].State, s[1].State})
		assert.False(t, s[0].At.IsZero())
		assert.Equal(t, s[1].At, st.rec.WaitOver(sha, nil))
	})
	t.Run("a record from before the waits were kept", func(t *testing.T) {
		st := &oneRecord{}
		push(&st.rec)
		_, _, err := delivery.Change(t.Context(), st, &model.Delivery{}, deploy)
		require.NoError(t, err)
		require.Len(t, st.rec.States, 2)
		assert.Zero(t, st.rec.States[0].At)
		assert.False(t, st.rec.WaitOver(sha, nil).IsZero())
	})
	t.Run("nothing to save", func(t *testing.T) {
		st := &oneRecord{}
		push(&st.rec)
		_, saved, err := delivery.Change(t.Context(), st, &model.Delivery{}, func(*model.Delivery) bool { return false })
		require.NoError(t, err)
		assert.False(t, saved)
		assert.Empty(t, st.rec.States)
	})
}
