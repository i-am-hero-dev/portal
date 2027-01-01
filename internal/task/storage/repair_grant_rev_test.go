//go:build integration

package storage_test

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// A save that was checked before the grant must fail and be checked again.
func TestGrantRepair_RaisesTheRevision(t *testing.T) {
	t.Parallel()
	s := repairs(t)
	ctx, k := s.repairTask("tenant-grant-rev")
	before := s.stored(ctx, k.ID).Rev
	s.True(s.grant(ctx, k.ID, bson.NewObjectID()))
	s.Greater(s.stored(ctx, k.ID).Rev, before)
}
