package repofile

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Forget drops failed answers, so that these links are read again.
func (s *Store) Forget(ctx context.Context, taskID bson.ObjectID, links []string) error {
	failed, err := ofTask(ctx, taskID, bson.E{Key: "link", Value: bson.D{{Key: "$in", Value: links}}},
		bson.E{Key: "problem", Value: bson.D{{Key: "$gt", Value: ""}}})
	if err != nil {
		return err
	}
	if _, err = s.files.DeleteMany(ctx, failed); err != nil {
		return fmt.Errorf("forget failed repo files: %w", err)
	}
	return nil
}

// Keep drops every file of the task but these, and the bytes nobody else shows.
func (s *Store) Keep(ctx context.Context, taskID bson.ObjectID, links []string) error {
	if links == nil {
		links = []string{} // $nin takes no null
	}
	gone := bson.D{{Key: "$nin", Value: links}}
	mine, err := ofTask(ctx, taskID, bson.E{Key: "link", Value: gone})
	if err != nil {
		return err
	}
	// The bytes go first: a sweep finds the task by its files, so when a step
	// fails they must still be there for the next try.
	if err = s.release(ctx, taskID, gone); err != nil {
		return err
	}
	if _, err = s.files.DeleteMany(ctx, mine); err != nil {
		return fmt.Errorf("drop repo files: %w", err)
	}
	if len(links) == 0 {
		return nil
	}
	return s.dropWithoutBytes(ctx, taskID)
}

// dropWithoutBytes deletes the files of the task whose bytes it does not hold, so
// that they are read again. An earlier Keep left them when it released the bytes
// of a link and then failed, and the link was added again before the next try.
func (s *Store) dropWithoutBytes(ctx context.Context, taskID bson.ObjectID) error {
	// The rows are listed before the bytes: Save stores the bytes first, so what is saved
	// meanwhile is not in the list or has its bytes.
	rows, err := s.List(ctx, taskID)
	if err != nil {
		return err
	}
	used, err := owned(ctx, bson.E{Key: "uses.task", Value: taskID})
	if err != nil {
		return err
	}
	cur, err := s.blobs.Find(ctx, used, options.Find().SetProjection(bson.D{{Key: "uses", Value: 1}}))
	if err != nil {
		return fmt.Errorf("list the bytes of repo files: %w", err)
	}
	var blobs []struct {
		Uses []use `bson:"uses"`
	}
	if err = cur.All(ctx, &blobs); err != nil {
		return fmt.Errorf("decode the bytes of repo files: %w", err)
	}
	held := []string{}
	for _, b := range blobs {
		for _, u := range b.Uses {
			if u.Task == taskID {
				held = append(held, u.Link)
			}
		}
	}
	lost := []bson.ObjectID{}
	for _, f := range rows {
		if f.Problem == "" && !slices.Contains(held, f.Link) {
			lost = append(lost, f.ID)
		}
	}
	if len(lost) == 0 {
		return nil
	}
	noBytes, err := ofTask(ctx, taskID, bson.E{Key: "_id", Value: bson.D{{Key: "$in", Value: lost}}})
	if err != nil {
		return err
	}
	if _, err = s.files.DeleteMany(ctx, noBytes); err != nil {
		return fmt.Errorf("drop repo files without bytes: %w", err)
	}
	return nil
}

// release drops the uses of blobs by the task's links that match gone, and the
// blobs of the tenant that nothing uses any more: also those of an earlier try
// that dropped the uses and then failed, because no task leads to them now.
func (s *Store) release(ctx context.Context, taskID bson.ObjectID, gone bson.D) error {
	used, err := owned(ctx, bson.E{Key: "uses.task", Value: taskID})
	if err != nil {
		return err
	}
	if _, err = s.blobs.UpdateMany(ctx, used,
		bson.D{{Key: "$pull", Value: bson.D{{Key: "uses", Value: bson.D{{Key: "task", Value: taskID}, {Key: "link", Value: gone}}}}}}); err != nil {
		return fmt.Errorf("release the bytes of repo files: %w", err)
	}
	// "uses.task" finds them in the index; $size alone would load every blob.
	unused, err := owned(ctx, bson.E{Key: "uses.task", Value: bson.D{{Key: "$exists", Value: false}}}, bson.E{Key: "uses", Value: bson.D{{Key: "$size", Value: 0}}})
	if err != nil {
		return err
	}
	if _, err = s.blobs.DeleteMany(ctx, unused); err != nil {
		return fmt.Errorf("delete the bytes of repo files: %w", err)
	}
	return nil
}
