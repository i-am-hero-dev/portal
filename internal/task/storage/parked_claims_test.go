//go:build integration

package storage_test

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Only an urgent task in progress whose active claim has waited long enough is read.
func (s *TaskStorageSuite) TestParkedClaims_WhichWaitTooLong() {
	const tenantID = "tenant-parked-read"
	ctx, now := tenantCtx(tenantID), utc.Now().Truncate(time.Millisecond)
	want := map[string]bool{}
	for name, tc := range map[string]struct {
		set    bson.M
		parked bool
	}{
		"critical":          {bson.M{}, true},
		"high":              {bson.M{"priority": model.PriorityHigh}, true},
		"a short wait":      {bson.M{"claim.waits.at": now.Add(-14 * time.Minute)}, false},
		"medium":            {bson.M{"priority": model.PriorityMedium}, false},
		"the claim ran out": {bson.M{"claim.expiresAt": now.Add(-time.Minute)}, false},
		"it does not wait":  {bson.M{"claim.waits": nil}, false},
		"handed over":       {bson.M{"status": model.StatusReview}, false},
		"on hold":           {bson.M{"status": model.StatusHold, "heldFrom": model.StatusInProgress}, false},
		"deleted":           {bson.M{"deletedAt": now}, false},
	} {
		key := "PARKED-" + bson.NewObjectID().Hex()
		seen := s.parked(ctx, tenantID, key)
		if len(tc.set) > 0 {
			_, err := s.ses.Collection("tasks").UpdateByID(ctx, seen.ID, bson.M{"$set": tc.set})
			s.Require().NoError(err, name)
		}
		if tc.parked {
			want[key] = true
		}
	}
	got, err := s.store.ParkedClaims(ctx, now.Add(-model.MaxParkedWait), now)
	s.Require().NoError(err)
	var keys, expected []string
	for _, t := range got {
		if t.TenantID == tenantID {
			keys = append(keys, t.Key)
		}
	}
	for k := range want {
		expected = append(expected, k)
	}
	slices.Sort(keys)
	slices.Sort(expected)
	s.Equal(expected, keys)
}
