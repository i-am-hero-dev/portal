package temporal

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
)

// outbox keeps the marks in memory; storage.Pending is tested against MongoDB. With hold,
// Done and Later wait until their context ends, as a stuck write does, and record the
// deadline they had; listed records that of List.
type outbox struct {
	rows          []model.Pending
	hold          bool
	listed, wrote []time.Time
}

// wait is a write that hangs until its context ends, or for a second at most.
func (o *outbox) wait(ctx context.Context) error {
	d, _ := ctx.Deadline()
	o.wrote = append(o.wrote, d)
	if !o.hold {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
		return nil // the watchdog: a write that outlived the pass
	}
}

func (o *outbox) Mark(_ context.Context, tenantID string, ids []bson.ObjectID, person string, at time.Time) error {
	for _, id := range ids {
		found := false
		for i := range o.rows {
			if o.rows[i].TaskID == id {
				o.rows[i].ChangedAt, o.rows[i].Mark, found = at, bson.NewObjectID(), true
				if person != "" {
					o.rows[i].Person = person
				}
			}
		}
		if !found {
			o.rows = append(o.rows, model.Pending{TaskID: id, TenantID: tenantID, Person: person, ChangedAt: at, Mark: bson.NewObjectID()})
		}
	}
	return nil
}

func (o *outbox) List(ctx context.Context, limit int) ([]model.Pending, error) {
	d, _ := ctx.Deadline()
	o.listed = append(o.listed, d)
	return append([]model.Pending(nil), o.rows[:min(limit, len(o.rows))]...), nil
}

func (o *outbox) Done(ctx context.Context, r model.Pending) error {
	if err := o.wait(ctx); err != nil {
		return err // as MongoDB does
	}
	for i := range o.rows {
		if o.rows[i].TaskID == r.TaskID && o.rows[i].Mark == r.Mark {
			o.rows = append(o.rows[:i], o.rows[i+1:]...)
			return nil
		}
	}
	return nil
}

func (o *outbox) Later(ctx context.Context, r model.Pending, at time.Time) error {
	if err := o.wait(ctx); err != nil {
		return err
	}
	for i := range o.rows {
		if o.rows[i].TaskID == r.TaskID && o.rows[i].Mark == r.Mark {
			o.rows[i].ChangedAt = at
		}
	}
	return nil
}
