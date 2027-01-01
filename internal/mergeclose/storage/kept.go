// Package storage keeps what the daily look at merged tasks found.
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/pkg/mg"
)

// Kept is the MongoDB store of mergeclose.Kept: one row per found task of any tenant, by the id
// of the task.
type Kept struct{ coll *mongo.Collection }

var _ mergeclose.Kept = (*Kept)(nil)

// NewKept creates the store on the session's database.
func NewKept(ses *mg.Session) *Kept { return &Kept{coll: ses.Collection("mergeclose_found")} }

type keptRow struct {
	TaskID   string    `bson:"_id"`
	TenantID string    `bson:"tenantID"`
	Key      string    `bson:"key"`
	Pulls    string    `bson:"pulls"`
	Since    time.Time `bson:"since"`
}

// Keep adds the tasks that are not there. One that is keeps its first time: it may have been
// closed since.
func (k *Kept) Keep(ctx context.Context, found []mergeclose.Found, since time.Time) error {
	for _, f := range found {
		row := keptRow{TaskID: f.TaskID, TenantID: f.TenantID, Key: f.Key, Pulls: f.Pulls, Since: since}
		_, err := k.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: f.TaskID}}, bson.D{{Key: "$setOnInsert", Value: row}}, options.UpdateOne().SetUpsert(true))
		if err != nil && !mongo.IsDuplicateKeyError(err) {
			return fmt.Errorf("keep the found task %s: %w", f.Key, err)
		}
	}
	return nil
}

// All returns the kept tasks of all tenants.
func (k *Kept) All(ctx context.Context) ([]mergeclose.Noted, error) {
	cur, err := k.coll.Find(ctx, bson.D{}, options.Find().SetSort(bson.D{{Key: "tenantID", Value: 1}, {Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the kept tasks: %w", err)
	}
	var rows []keptRow
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("read the kept tasks: %w", err)
	}
	out := make([]mergeclose.Noted, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, mergeclose.Noted{Found: mergeclose.Found{TenantID: r.TenantID, TaskID: r.TaskID, Key: r.Key, Pulls: r.Pulls}, Since: r.Since})
	}
	return out, nil
}

// Drop takes a task out; one that is not there is no error.
func (k *Kept) Drop(ctx context.Context, taskID string) error {
	if _, err := k.coll.DeleteOne(ctx, bson.D{{Key: "_id", Value: taskID}}); err != nil {
		return fmt.Errorf("drop a kept task: %w", err)
	}
	return nil
}
