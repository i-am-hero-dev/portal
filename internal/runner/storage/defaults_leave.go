package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/mg"
)

// opUnset is the MongoDB update that removes fields.
const opUnset = "$unset"

// ForgetPerson removes person's own part (model.OwnDefaults) from the run
// defaults of the session tenant's projects: their machine, what a run may do
// on it, and the repos they opened to others. If they come back, they choose
// again. The new revision stops a save made from the row as it was before.
func (s *DefaultStorage) ForgetPerson(ctx context.Context, person string) error {
	field := "members." + person
	_, err := s.coll.UpdateMany(ctx, mg.MustWithTenant(ctx, bson.D{{Key: field, Value: bson.D{{Key: "$exists", Value: true}}}}),
		bson.D{{Key: opUnset, Value: bson.D{{Key: field, Value: ""}}}, {Key: "$set", Value: bson.D{{Key: "rev", Value: bson.NewObjectID()}}}})
	if err != nil {
		return fmt.Errorf("remove a person's part of the run defaults: %w", err)
	}
	return nil
}
