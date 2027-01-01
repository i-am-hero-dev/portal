package migrations

import (
	"context"
	"fmt"
	"strconv"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// TaskLinkKeys backfills links[].key (the normalised URL, taskmodel.LinkKey)
// on tasks whose links were saved before the key existed, so "tasks sharing
// this link" also finds them. New and edited links get their key on write.
// Idempotent: only links without a key are touched, and each is written by
// position ($set links.N.key), so a concurrent edit that replaced the list
// is not overwritten wholesale (its links already carry keys).
func TaskLinkKeys(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     24,
		Description: "backfill tasks.links.key for the shared-link lookup",
		Database:    "mongodb",
		Up: func(ctx context.Context) error {
			coll := session.Collection("tasks")
			cur, err := coll.Find(ctx, bson.D{{Key: "links", Value: bson.D{
				{Key: "$elemMatch", Value: bson.D{{Key: "key", Value: nil}}}, // nil matches a missing key
			}}})
			if err != nil {
				return fmt.Errorf("find tasks without link keys: %w", err)
			}
			defer cur.Close(ctx) //nolint:errcheck // read cursor at the end of a one-off migration
			for cur.Next(ctx) {
				var t struct {
					ID    bson.ObjectID    `bson:"_id"`
					Links []taskmodel.Link `bson:"links"`
				}
				if err := cur.Decode(&t); err != nil {
					return fmt.Errorf("decode task: %w", err)
				}
				set := bson.D{}
				for i, l := range t.Links {
					if k := taskmodel.LinkKey(l.URL); l.Key == "" && k != "" {
						set = append(set, bson.E{Key: "links." + strconv.Itoa(i) + ".key", Value: k})
					}
				}
				if len(set) == 0 {
					continue
				}
				if _, err := coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: t.ID}}, bson.D{{Key: "$set", Value: set}}); err != nil {
					return fmt.Errorf("set link keys of %s: %w", t.ID.Hex(), err)
				}
			}
			return cur.Err()
		},
	}
}
