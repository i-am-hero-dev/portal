// Package attachment — held.go: files sent before what they belong to exists.
// The new-task form and the assistant chat upload straight to the object
// storage first and send only the upload tokens. The waiter checks each file
// and keeps it "held": on no task and visible to nobody. The request that
// creates the task or sends the message takes it. A held file nobody takes is
// removed by a workflow.
package attachment

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	// heldFor is how long after its upload a held file can be taken.
	heldFor = 30 * time.Minute
	// HeldDrop is when an untaken file is removed; later than heldFor, so a
	// file is never removed while its token still works.
	HeldDrop = 45 * time.Minute
)

// ErrHeldGone: the token is unknown, too old, already used, or its file did
// not pass the check.
var ErrHeldGone = errx.Validation("an attached file is no longer available; pick it again")

// WithHeldExpiry sets how the waiter schedules the removal of a held file.
func (s *Service) WithHeldExpiry(schedule func(context.Context, DirectInput) error) *Service {
	s.expireHeld = schedule
	return s
}

// heldID is the id of the checked file behind an upload token of this tenant.
func (s *Service) heldID(ctx context.Context, token string) (bson.ObjectID, error) {
	l, err := s.findDirectLink(ctx, token)
	if errors.Is(err, ErrLinkInvalid) {
		return bson.NilObjectID, ErrHeldGone
	}
	if err != nil {
		return bson.NilObjectID, err
	}
	if !l.Held || l.TenantID != tenant.MustGet(ctx) || l.Direct == nil || l.Direct.State != "ready" {
		return bson.NilObjectID, ErrHeldGone
	}
	return l.ID, nil
}

// Held returns the held file of an upload token, without its bytes.
func (s *Service) Held(ctx context.Context, token string) (*Attachment, error) {
	id, err := s.heldID(ctx, token)
	if err != nil {
		return nil, err
	}
	a, err := s.meta(ctx, id)
	if errors.Is(err, ErrNotFound) || (err == nil && !a.Held) {
		return nil, ErrHeldGone
	}
	return a, err
}

// Take puts a held file on a task and returns it with its bytes, which the
// record keeps only until now. The caller has already checked the task.
func (s *Service) Take(ctx context.Context, token string, taskID bson.ObjectID) (*Attachment, error) {
	id, err := s.heldID(ctx, token)
	if err != nil {
		return nil, err
	}
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}}))
	if err != nil {
		return nil, fmt.Errorf("count attachments: %w", err)
	}
	if n >= MaxPerTask {
		return nil, ErrTooMany
	}
	var a Attachment // as it was before the update, so with the bytes
	now := utc.Now()
	err = s.coll.FindOneAndUpdate(ctx,
		mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "held", Value: true}}),
		bson.D{
			{Key: "$set", Value: bson.D{{Key: "taskID", Value: taskID}, {Key: "createdAt", Value: now}}},
			{Key: "$unset", Value: bson.D{{Key: "held", Value: ""}, {Key: "data", Value: ""}}},
		}).Decode(&a)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrHeldGone
	}
	if err != nil {
		return nil, fmt.Errorf("take held attachment: %w", err)
	}
	a.TaskID, a.CreatedAt, a.Held = taskID, now, false
	if s.watcher != nil {
		s.watcher.TaskChanged(ctx, task.Change{TaskID: taskID, Kind: task.ChangeAttachment, Text: a.Name})
	}
	return &a, nil
}

// dropHeld removes a held file nobody took. It runs on the waiter. The record is
// first marked, so that nobody can take it any more, and goes last, so that a
// repeated run still finds the object to delete.
func (s *Service) dropHeld(ctx context.Context, in DirectInput) error {
	ctx = tenant.Set(ctx, in.TenantID)
	mine := func(state string) bson.D {
		return mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: in.LinkID}, {Key: state, Value: true}})
	}
	if _, err := s.coll.UpdateOne(ctx, mine("held"), bson.D{
		{Key: "$set", Value: bson.D{{Key: "dropped", Value: true}}},
		{Key: "$unset", Value: bson.D{{Key: "held", Value: ""}, {Key: "data", Value: ""}}},
	}); err != nil {
		return fmt.Errorf("mark held attachment: %w", err)
	}
	var a Attachment
	err := s.coll.FindOne(ctx, mine("dropped")).Decode(&a)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil // taken, refused by the check, or removed already
	}
	if err != nil {
		return fmt.Errorf("find dropped attachment: %w", err)
	}
	remove := s.deleteObject
	if remove == nil {
		remove = s.blobs.Delete
	}
	if err = remove(ctx, a.Key); err != nil {
		return fmt.Errorf("delete held object: %w", err)
	}
	if _, err = s.coll.DeleteOne(ctx, mine("dropped")); err != nil {
		return fmt.Errorf("drop held attachment: %w", err)
	}
	return nil
}

// meta is Get without the file's bytes.
func (s *Service) meta(ctx context.Context, id bson.ObjectID) (*Attachment, error) {
	var a Attachment
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}}),
		options.FindOne().SetProjection(bson.D{{Key: "data", Value: 0}})).Decode(&a)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get attachment: %w", err)
	}
	return &a, nil
}
