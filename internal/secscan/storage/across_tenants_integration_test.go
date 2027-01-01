//go:build integration

package storage

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/tenant"
)

func projectsOf(scans []model.Scan) []string {
	out := []string{}
	for i := range scans {
		out = append(out, scans[i].TenantID+" "+scans[i].ProjectID.Hex())
	}
	return out
}

// The waiter asks without a tenant and gets the scans of all of them.
func TestMongo_ScansOfAllTenants(t *testing.T) {
	alice, s, on := open(t)
	bob, off, bobs := tenant.Set(alice, "bob"), bson.NewObjectID(), bson.NewObjectID()
	require.NoError(t, s.SetInterval(alice, on, 0, 7, false))
	require.NoError(t, s.SetInterval(alice, off, 0, 7, false))
	require.NoError(t, s.SetInterval(alice, off, 1, 0, false))
	require.NoError(t, s.SetInterval(bob, bobs, 0, 1, false))
	require.NoError(t, s.SetIDKey(alice, off, "", "sealed"))
	require.NoError(t, s.SetIDKey(bob, bobs, "", "sealed too"))

	got, err := s.On(context.Background())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"alice " + on.Hex(), "bob " + bobs.Hex()}, projectsOf(got))
	got, err = s.WithIDKey(context.Background())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"alice " + off.Hex(), "bob " + bobs.Hex()}, projectsOf(got), "also of a scan that is off")
}

func TestMongo_TheKeyIsReplacedOnlyFromWhatWasRead(t *testing.T) {
	ctx, s, id := open(t)
	require.ErrorIs(t, s.SetIDKey(ctx, id, "", "one"), secscan.ErrMoved, "no record")
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	require.ErrorIs(t, s.SetIDKey(ctx, id, "an older value", "x"), secscan.ErrMoved, "there is none yet")

	var wg sync.WaitGroup
	errs, keys := make([]error, 2), []string{"one", "two"}
	for i := range errs {
		wg.Go(func() { errs[i] = s.SetIDKey(ctx, id, "", keys[i]) })
	}
	wg.Wait()
	won := 0
	if errs[0] != nil {
		won = 1
	}
	require.NoError(t, errs[won])
	require.ErrorIs(t, errs[1-won], secscan.ErrMoved)
	key := func() string {
		scan, err := s.Get(ctx, id)
		require.NoError(t, err)
		return scan.IDKey
	}
	assert.Equal(t, keys[won], key(), "both use the one that was stored first")

	require.ErrorIs(t, s.SetIDKey(tenant.Set(ctx, "bob"), id, key(), "x"), secscan.ErrMoved, "another tenant")
	require.NoError(t, s.SetIDKey(ctx, id, key(), "sealed again"))
	require.ErrorIs(t, s.SetIDKey(ctx, id, keys[won], "x"), secscan.ErrMoved, "sealed again by another waiter")
	assert.Equal(t, "sealed again", key())
}
