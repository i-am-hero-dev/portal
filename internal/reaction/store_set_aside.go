package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/utc"
)

// errFinishing: the review of the commit that was set aside is not ended yet. Its record is
// finished first, and the plan is tried again.
var errFinishing = errors.New("an earlier review of the commit is still being ended")

// Finished marks that nothing follows from the record any more.
func (s *Store) Finished(ctx context.Context, id bson.ObjectID) error {
	_, err := s.update(ctx, bson.D{{Key: "_id", Value: id}}, bson.D{{Key: "$set", Value: bson.D{{Key: "finished", Value: true}, {Key: "updatedAt", Value: utc.Now()}}}})
	return err
}

// dropSetAside removes a record that was set aside, so that a new one takes its place, with
// attempts and effects of its own. Only one that is finished: its verdict is on the task
// as a comment then. No time stands in for that.
func (s *Store) dropSetAside(ctx context.Context, f bson.D) error {
	if _, err := s.col.DeleteOne(ctx, append(slices.Clone(f), bson.E{Key: "verdict.foreign", Value: true}, bson.E{Key: "finished", Value: true})); err != nil {
		return fmt.Errorf("drop the review that was set aside: %w", err)
	}
	return nil
}
