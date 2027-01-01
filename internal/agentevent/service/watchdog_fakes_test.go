package service

import (
	"bytes"
	"context"
	"sort"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

// fakeStalls is an in-memory StallStorage with the same uniqueness and
// claim rules as the Mongo one.
type fakeStalls struct {
	// markErr fails MarkNotified; beginErr is returned by BeginDelivery although
	// the write was applied.
	markErr, beginErr error
	mu                sync.Mutex
	sessions          []model.Session
	stalls            []*model.Stall
	// afterClaim runs once a claim was taken, to change the world in between.
	afterClaim func()
}

var _ agentevent.StallStorage = (*fakeStalls)(nil)

func (f *fakeStalls) SilentHolders(_ context.Context, before, since time.Time, _ int) ([]model.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Session
	for i := range f.sessions {
		s := f.sessions[i]
		if s.TaskID != nil && !s.Closed && s.EndedAt == nil && s.LastEventAt.Before(before) && s.LastEventAt.After(since) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeStalls) OpenStall(_ context.Context, st *model.Stall) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.stalls {
		if x.TenantID == st.TenantID && x.SessionID == st.SessionID && x.LastEventAt.Equal(st.LastEventAt) {
			if x.ClosedAt != nil && x.ClosedWhy == model.StallMachineGone {
				x.ClosedAt, x.ClosedWhy = nil, ""
				at := st.DetectedAt
				x.ReopenedAt = &at
				return true, nil
			}
			return false, nil
		}
	}
	st.ID = bson.NewObjectID()
	c := *st
	f.stalls = append(f.stalls, &c)
	return true, nil
}

func (f *fakeStalls) open() []model.Stall {
	var out []model.Stall
	for _, x := range f.stalls {
		if x.ClosedAt == nil {
			out = append(out, *x)
		}
	}
	return out
}

func (f *fakeStalls) OpenStalls(_ context.Context, after bson.ObjectID, limit int) ([]model.Stall, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Stall
	open := f.open()
	for i := range open {
		x := open[i]
		if after.IsZero() || bytes.Compare(x.ID[:], after[:]) > 0 {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].ID[:], out[j].ID[:]) < 0 })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeStalls) OpenStallsOf(_ context.Context, tenantID string) ([]model.Stall, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Stall
	open := f.open()
	for i := range open {
		x := open[i]
		if x.TenantID == tenantID {
			out = append(out, x)
		}
	}
	return out, nil
}

func (f *fakeStalls) byID(id bson.ObjectID) *model.Stall {
	for _, x := range f.stalls {
		if x.ID == id {
			return x
		}
	}
	return nil
}

func (f *fakeStalls) CloseStall(_ context.Context, id bson.ObjectID, at time.Time, why string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.byID(id); x != nil && x.ClosedAt == nil {
		x.ClosedAt = &at
		x.ClosedWhy = why
	}
	return nil
}

func (f *fakeStalls) SessionOf(_ context.Context, tenantID, sessionID string) (*model.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.sessions {
		if f.sessions[i].TenantID == tenantID && f.sessions[i].SessionID == sessionID {
			c := f.sessions[i]
			return &c, nil
		}
	}
	return nil, agentevent.ErrSessionNotFound
}

// pending mirrors the storage filter: open, and no push state or a stale
// "sending" (older than the lease or without a timestamp).
func pending(x *model.Stall, now time.Time, lease time.Duration) bool {
	if x.ClosedAt != nil {
		return false
	}
	if !due(x, now) {
		return false
	}
	if x.Notify == "" {
		return true
	}
	return x.Notify == model.NotifySending && (x.NotifyAt == nil || x.NotifyAt.Before(now.Add(-lease)))
}

func due(x *model.Stall, now time.Time) bool { return x.NextTryAt == nil || !x.NextTryAt.After(now) }

func (f *fakeStalls) PendingStalls(_ context.Context, now time.Time, lease time.Duration, limit int) ([]model.Stall, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []model.Stall
	for _, x := range f.stalls {
		if pending(x, now, lease) {
			out = append(out, *x)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].NextTryAt, out[j].NextTryAt
		switch {
		case a == nil && b != nil:
			return true
		case a != nil && b == nil:
			return false
		case a != nil && !a.Equal(*b):
			return a.Before(*b)
		}
		return out[i].DetectedAt.Before(out[j].DetectedAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeStalls) ClaimNotify(_ context.Context, id bson.ObjectID, now time.Time, lease time.Duration) (bson.ObjectID, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x := f.byID(id)
	if x == nil || !pending(x, now, lease) {
		return bson.ObjectID{}, false, nil
	}
	x.Notify = model.NotifySending
	x.NotifyAt = &now
	x.NotifyToken = bson.NewObjectID()
	if f.afterClaim != nil {
		defer f.afterClaim()
	}
	return x.NotifyToken, true, nil
}

func (f *fakeStalls) MarkNotified(_ context.Context, id, token bson.ObjectID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x := f.byID(id)
	if f.markErr != nil {
		return false, f.markErr
	}
	if x == nil || x.Notify != model.NotifyDelivering || x.NotifyToken != token {
		return false, nil
	}
	x.Notify = model.NotifySent
	return true, nil
}

func (f *fakeStalls) BeginDelivery(_ context.Context, id, token bson.ObjectID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x := f.byID(id)
	if x == nil || x.ClosedAt != nil || x.Notify != model.NotifySending || x.NotifyToken != token {
		return false, nil
	}
	x.Notify = model.NotifyDelivering
	return true, f.beginErr
}

func (f *fakeStalls) RetryNotify(ctx context.Context, id, token bson.ObjectID, next time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.byID(id); x != nil && (x.Notify == model.NotifySending || x.Notify == model.NotifyDelivering) && x.NotifyToken == token {
		x.Notify, x.NotifyAt, x.NotifyToken = "", nil, bson.ObjectID{}
		x.Attempts++
		x.NextTryAt = &next
	}
	return nil
}

func (f *fakeStalls) ReleaseNotify(_ context.Context, id, token bson.ObjectID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.byID(id); x != nil && x.Notify == model.NotifySending && x.NotifyToken == token {
		x.Notify, x.NotifyAt, x.NotifyToken = "", nil, bson.ObjectID{}
	}
	return nil
}

func (f *fakeStalls) EnsureIndexes(context.Context) error { return nil }
