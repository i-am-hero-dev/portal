package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// MemberIDs lists who belongs to a tenant. The personal tenant of a user is
// theirs by definition, so when its membership record has not been written
// yet (an account older than the registry) the owner is still listed.
func (s *Service) MemberIDs(ctx context.Context, tenantID string) ([]string, error) {
	tid, err := bson.ObjectIDFromHex(tenantID)
	if err != nil {
		return nil, errx.Validation("tenant id is not valid")
	}
	members, err := s.store.MembersOf(ctx, tid)
	if err != nil {
		return nil, err
	}
	if len(members) == 0 {
		return []string{tid.Hex()}, nil
	}
	out := make([]string, 0, len(members))
	for _, m := range members {
		out = append(out, m.UserID.Hex())
	}
	return out, nil
}
