package service

import (
	"context"
	"slices"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// hands sets the answers of the reads and writes of a hand-out.
func (r *handRig) hands(events *mocks.Events, out *mocks.HandOuts) {
	a := mock.Anything
	events.EXPECT().CriticalOpen(a, a, a, a).RunAndReturn(func(ctx context.Context, _ bson.ObjectID, _ time.Time, may func(context.Context, *taskmodel.Task) error) (*orchestrator.CriticalStep, error) {
		for _, t := range r.asked {
			_ = may(ctx, t) // only its reads count here
		}
		if !r.critical {
			return nil, r.criticalErr
		}
		return &orchestrator.CriticalStep{TaskKey: "DEMO-80", Step: orchestrator.CriticalToStart}, r.criticalErr
	}).Maybe()
	events.EXPECT().UnheldBacks(a, a, a).RunAndReturn(func(context.Context, *orchestrator.StuckQuery, []string) ([]orchestrator.UnheldBack, error) {
		return r.unheld(), r.backsErr
	}).Maybe()
	events.EXPECT().UnsentWork(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, time.Time) ([]orchestrator.UnheldBack, error) {
		return slices.Clone(r.unsent), nil
	}).Maybe()
	events.EXPECT().Startable(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, time.Time) ([]taskmodel.Task, error) {
		r.scans++
		return slices.Clone(r.work), nil
	}).Maybe()
	events.EXPECT().Paused(a, a, a).RunAndReturn(func(_ context.Context, ids []string, _ time.Time) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !r.paused[id] }), nil
	}).Maybe()
	events.EXPECT().Subtree(a, a, a).RunAndReturn(func(context.Context, bson.ObjectID, string) (map[bson.ObjectID]bool, error) {
		r.trees++
		return r.goal, nil
	}).Maybe()
	events.EXPECT().InSubtree(a, a, a, a).RunAndReturn(func(_ context.Context, _ bson.ObjectID, _ string, id bson.ObjectID) (bool, error) {
		r.walks = append(r.walks, id)
		return r.goal[id], nil
	}).Maybe()
	events.EXPECT().ReadyNow(a, a, a).RunAndReturn(func(_ context.Context, t *taskmodel.Task, _ time.Time) (bool, error) { return !r.notReady[t.ID], nil }).Maybe()
	events.EXPECT().ReserveSession(a, a, a, a, a).RunAndReturn(func(_ context.Context, id string, look bson.ObjectID, _, _ time.Time) (bool, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.reserved, r.looks = append(r.reserved, id), append(r.looks, look)
		return !r.elsewhere[id], nil
	}).Maybe()
	events.EXPECT().EndLook(a, a, a).RunAndReturn(func(_ context.Context, ids []string, look bson.ObjectID) error {
		r.ended = append(r.ended, look)
		return nil
	}).Maybe()
	out.EXPECT().MayStart(a, a).RunAndReturn(func(_ context.Context, t *taskmodel.Task) error {
		if r.mayStart != nil {
			return r.mayStart(t)
		}
		return nil
	}).Maybe()
	out.EXPECT().Held(a, a).RunAndReturn(func(context.Context, *taskmodel.Task) error { return r.held }).Maybe()
	out.EXPECT().Decline(a, a).RunAndReturn(func(_ context.Context, d *orchestrator.Declined) error {
		if r.decline != nil {
			return r.decline(d)
		}
		return nil
	}).Maybe()
	r.writes(out)
}

// writes are the mocks of the writes of a hand-out. Give asks the checks as its contract says.
func (r *handRig) writes(out *mocks.HandOuts) {
	out.EXPECT().Give(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, h *orchestrator.HandOut) error {
		if r.give != nil {
			if err := r.give(ctx, h); err != nil {
				return err
			}
		}
		if err := h.Check(ctx, h.Task); err != nil {
			return err
		}
		if r.between != nil {
			r.between(h.SessionID)
		}
		if err := h.After(ctx, h.Task); err != nil {
			return err
		}
		r.given = append(r.given, *h)
		return nil
	}).Maybe()
	out.EXPECT().Send(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, u *orchestrator.UnheldBack) error {
		if r.send != nil {
			if err := r.send(ctx, u); err != nil {
				return err
			}
		}
		if u.Recheck != nil {
			if err := u.Recheck(ctx, u.Task); err != nil {
				return err
			}
		}
		r.sent = append(r.sent, u.Task.Assignment.SessionID+":"+u.Task.Key)
		return nil
	}).Maybe()
	out.EXPECT().Say(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, u *orchestrator.UnheldBack, _, text string) error {
		if r.sayErr == nil {
			r.said = append(r.said, u.Task.Key+":"+text)
		}
		return r.sayErr
	}).Maybe()
}
