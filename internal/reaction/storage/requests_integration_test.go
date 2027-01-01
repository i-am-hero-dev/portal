//go:build integration

package storage_test

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// However many reviews came after it, the request to a session is found.
func (s *StoreSuite) TestStore_ARequestIsListedHoweverOld() {
	ctx, task := tenant.Set(context.Background(), "tenant-"+bson.NewObjectID().Hex()), bson.NewObjectID()
	r, _, err := s.store.Request(ctx, request(task, first, tasktier.ReviewCodex, tasktier.HoldsNone))
	s.Require().NoError(err)
	id := bson.NewObjectID()
	ok, err := s.store.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: id, Session: "codex-a"})
	s.Require().NoError(err)
	s.Require().True(ok)
	for i := range 60 {
		review := []string{tasktier.ReviewCheck, tasktier.ReviewCodex}[i%2]
		_, _, err = s.store.Request(ctx, request(task, fmt.Sprintf("%040x", i), review, tasktier.HoldsNone))
		s.Require().NoError(err)
	}
	rs, err := s.store.Requests(ctx, task)
	s.Require().NoError(err)
	q := reaction.RequestOf(rs, id.Hex())
	s.Require().NotNil(q)
	s.True(q.Open)
}
