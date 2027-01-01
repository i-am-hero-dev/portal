//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// S18, the second half: inside a transaction the read for the close gate sees what that
// transaction wrote. A read from outside does not, until it is committed.
func TestStore_TheReadForTheCloseGateInATransaction(t *testing.T) {
	ses := dockermongo.ReplicaSet(t)
	s := storage.New(ses)
	ctx := tenant.Set(t.Context(), "alice")
	require.NoError(t, s.EnsureIndexes(ctx))
	epic, task := bson.NewObjectID(), bson.NewObjectID()
	r := ended(t, s, ctx, epic, 1, model.StateFound, model.KindDefect, model.KindBeyond)
	defect, idea := r.Filings[0].Key, r.Filings[1].Key
	read := func(ctx context.Context) map[string]string {
		got, err := s.Unsettled(ctx, epic)
		require.NoError(t, err)
		have := map[string]string{}
		for _, f := range got {
			have[f.Key] = f.State
		}
		return have
	}
	before := map[string]string{defect: model.FilingPending, idea: model.FilingPending}
	after := map[string]string{defect: model.FilingFiled}

	session, err := ses.Client().StartSession()
	require.NoError(t, err)
	defer session.EndSession(context.WithoutCancel(ctx))
	_, err = session.WithTransaction(ctx, func(tx context.Context) (any, error) {
		for key, f := range map[string]*model.Filing{
			defect: {State: model.FilingFiled, TaskID: &task},
			idea:   {State: model.FilingCancelled, Reason: "the epic is deleted"},
		} {
			ok, err := s.Settle(tx, r.ID, key, f, utc.Now())
			if err != nil {
				return nil, err // as it is: a passing conflict is tried again
			}
			assert.True(t, ok)
		}
		assert.Equal(t, after, read(tx), "its own writes")
		assert.Equal(t, before, read(ctx), "from outside, before the commit")
		return nil, nil
	})
	require.NoError(t, err)
	assert.Equal(t, after, read(ctx), "after the commit")
}
