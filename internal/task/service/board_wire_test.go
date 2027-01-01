package service_test

import (
	"context"
	"slices"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func (b *board) wireReads() {
	e := b.store.EXPECT()
	e.FindByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
		if t := b.row(ctx, id); t != nil {
			return t, nil
		}
		return nil, task.ErrTaskNotFound
	}).Maybe()
	e.FindByKey(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, key string) (*model.Task, error) {
		for _, id := range b.order {
			if t := b.row(ctx, id); t != nil && t.Key == key {
				return t, nil
			}
		}
		return nil, task.ErrTaskNotFound
	}).Maybe()
	e.FindByParentID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) ([]*model.Task, error) {
		return b.children(ctx, id), nil
	}).Maybe()
	e.FindByProjectID(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	e.CountByParentAndStatus(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, status string) (n int64, err error) {
		if b.count != nil {
			if err = b.count(); err != nil {
				return 0, err
			}
		}
		for _, t := range b.children(ctx, id) {
			if !slices.Contains([]string{status, model.StatusCancelled, model.StatusSomeday}, t.Status) {
				n++
			}
		}
		return n, nil
	}).Maybe()
	e.CountSubtasks(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, ids []bson.ObjectID) (map[string]model.SubtaskCount, error) {
		out := map[string]model.SubtaskCount{}
		for _, id := range ids {
			var c model.SubtaskCount
			for _, t := range b.children(ctx, id) {
				c.Total++
				if t.Status == model.StatusDone {
					c.Done++
				}
			}
			out[id.Hex()] = c
		}
		return out, nil
	}).Maybe()
}

func (b *board) wireWrites() {
	e := b.store.EXPECT()
	e.NextNumber(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) (int64, error) {
		b.numbers[id]++
		return b.numbers[id], nil
	}).Maybe()
	e.Create(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, t *model.Task) error {
		write := func() error {
			if _, taken := b.rows[t.ID]; taken {
				return errKeyTaken
			}
			if t.ID.IsZero() {
				t.ID = bson.NewObjectID()
			}
			t.TenantID, t.CreatedAt, t.UpdatedAt = tenant.Get(ctx), utc.Now(), utc.Now()
			b.writes++
			b.put(t)
			return nil
		}
		if b.create != nil {
			return b.create(ctx, t, write)
		}
		return write()
	}).Maybe()
	e.Update(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, t *model.Task) error {
		if b.update != nil {
			return b.update(ctx, t, func() error { return b.save(ctx, t) })
		}
		return b.save(ctx, t)
	}).Maybe()
	e.SoftDelete(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) error {
		return b.change(ctx, id, func(t *model.Task) error { now := utc.Now(); t.DeletedAt = &now; return nil })
	}).Maybe()
	e.AddLink(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, l model.Link, _ model.LinkChange) error {
		return b.change(ctx, id, func(t *model.Task) error { t.Links = append(t.Links, l); return nil })
	}).Maybe()
	e.MarkStale(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, at time.Time, days int) error {
		return b.change(ctx, id, func(t *model.Task) error { t.StaleAt, t.DaysSinceLastChange = &at, days; return nil })
	}).Maybe()
	e.ClearStale(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) error {
		return b.change(ctx, id, func(t *model.Task) error { t.StaleAt, t.DaysSinceLastChange = nil, 0; return nil })
	}).Maybe()
}

// save is the guarded write of a whole task.
func (b *board) save(ctx context.Context, t *model.Task) error {
	now := b.row(ctx, t.ID)
	switch {
	case now == nil && t.PendingRev == nil:
		return task.ErrTaskNotFound
	case now == nil || t.PendingRev != nil && *t.PendingRev != now.Rev:
		return task.ErrTaskChanged
	}
	stored := *t
	stored.Rev, stored.UpdatedAt = now.Rev+1, utc.Now()
	stored.StaleAt, stored.DaysSinceLastChange = now.StaleAt, now.DaysSinceLastChange // not of a save
	b.writes++
	b.put(&stored)
	if t.PendingRev != nil {
		t.Rev, t.PendingRev = stored.Rev, nil
	}
	t.PendingHostedStop, t.PendingTier = false, nil
	return nil
}
