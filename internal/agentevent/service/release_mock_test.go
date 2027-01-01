package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// releaseMocks is session "s1" of a Claude process "tok#7-100-5", at t0+3h. It was
// bound to A, B and C, an hour each, and C is the one with the open interval.
type releaseMocks struct {
	ctx     context.Context
	svc     *service.Service
	store   *mocks.Storage
	ivs     *mocks.IntervalStorage
	claims  *mocks.ClaimReader
	now     time.Time
	row     *model.Session
	a, b, c *taskmodel.Task
	own     []model.Interval
	others  []model.Interval
}

func newReleaseMocks(t *testing.T) *releaseMocks {
	t.Helper()
	m := &releaseMocks{
		store: mocks.NewStorage(t), ivs: mocks.NewIntervalStorage(t), claims: mocks.NewClaimReader(t), now: t0.Add(3 * time.Hour),
		ctx: actor.Set(tenant.Set(t.Context(), "u1"), actor.Actor{ID: "tok"}),
	}
	for i, at := range []**taskmodel.Task{&m.a, &m.b, &m.c} {
		from, bind := t0.Add(time.Duration(i)*time.Hour), bson.NewObjectID()
		task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-" + string(rune('1'+i))}
		task.Claim = &taskmodel.Claim{ActorID: "tok#7-100-5", OwnerID: "u1", ClaimedAt: from, ExpiresAt: m.now.Add(time.Hour)}
		iv := model.Interval{ID: bson.NewObjectID(), SessionID: "s1", TaskID: task.ID, TaskKey: task.Key, From: from, BindID: &bind}
		if i < 2 {
			to := from.Add(time.Hour)
			iv.To = &to
		}
		m.own, *at = append(m.own, iv), task
	}
	m.row = &model.Session{SessionID: "s1", TaskID: &m.c.ID, TaskKey: m.c.Key, BindID: m.own[2].BindID, MCPCallers: []string{"tok#7-100-5"}, LastHook: "Stop"}
	m.c.Claim = nil
	m.store.EXPECT().FindSession(mock.Anything, "s1").RunAndReturn(func(context.Context, string) (*model.Session, error) { return m.row, nil }).Maybe()
	m.ivs.EXPECT().IntervalsForSession(mock.Anything, "s1").RunAndReturn(func(context.Context, string) ([]model.Interval, error) { return m.own, nil }).Maybe()
	m.ivs.EXPECT().IntervalsForTasks(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, []bson.ObjectID) ([]model.Interval, error) {
		return append(append([]model.Interval{}, m.own...), m.others...), nil
	}).Maybe()
	var err error
	m.svc, err = service.New(service.Config{Storage: m.store, Intervals: m.ivs, Claims: m.claims, Tasks: areaTasks{}, Logger: zap.NewNop(), Clock: func() time.Time { return m.now }})
	require.NoError(t, err)
	return m
}

func (m *releaseMocks) readable() {
	m.claims.EXPECT().ByIDs(mock.Anything, mock.Anything).Return([]*taskmodel.Task{m.a, m.b, m.c}, nil)
}

func (m *releaseMocks) releaseC() error {
	return m.svc.EndTask(m.ctx, "s1", model.Binding{TaskID: m.c.ID, TaskKey: m.c.Key}, m.now)
}

func TestRelease_WhichTaskOpensAgain(t *testing.T) {
	taken := func(m *releaseMocks, task *taskmodel.Task) {
		m.others = append(m.others, model.Interval{SessionID: "s2", TaskID: task.ID, From: t0.Add(150 * time.Minute)})
	}
	for name, tc := range map[string]struct {
		change func(m *releaseMocks)
		want   string
	}{
		"the one claimed last":       {func(*releaseMocks) {}, "DEMO-2"},
		"the order is of the claims": {func(m *releaseMocks) { m.a.Claim.ClaimedAt = t0.Add(170 * time.Minute) }, "DEMO-1"},
		"B expired":                  {func(m *releaseMocks) { m.b.Claim.ExpiresAt = m.now }, "DEMO-1"},
		"B is of another process":    {func(m *releaseMocks) { m.b.Claim.ActorID = "tok#7-200-5" }, "DEMO-1"},
		"another session took B":     {func(m *releaseMocks) { taken(m, m.b) }, "DEMO-1"},
		"claimed without a name": {func(m *releaseMocks) {
			m.a.Claim.ActorID, m.b.Claim.ActorID = "tok", "tok"
			taken(m, m.b)
		}, "DEMO-1"},
		"B was only reviewed": {func(m *releaseMocks) { m.own = []model.Interval{m.own[0], m.own[2]} }, "DEMO-1"},
		"none is left":        {func(m *releaseMocks) { m.a.Claim = nil; taken(m, m.b) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := newReleaseMocks(t)
			m.readable()
			tc.change(m)
			next := mock.MatchedBy(func(b *model.Binding) bool { return b == nil && tc.want == "" || b != nil && b.TaskKey == tc.want })
			m.store.EXPECT().MoveBinding(mock.Anything, m.row, next, m.now).Return(true, nil).Once()
			m.ivs.EXPECT().SwitchInterval(mock.Anything, "s1", mock.Anything).RunAndReturn(func(_ context.Context, _ string, sw *model.IntervalSwitch) error {
				assert.Equal(t, m.c.ID, sw.End.TaskID)
				assert.Equal(t, m.now, sw.At)
				assert.Equal(t, tc.want == "", sw.Next == nil)
				return nil
			}).Once()
			require.NoError(t, m.releaseC())
		})
	}
}

// Nothing changes: a late notice may be about a task that is held again. The next
// event of the session looks again.
func TestRelease_ClaimsUnknown(t *testing.T) {
	m := newReleaseMocks(t)
	m.claims.EXPECT().ByIDs(mock.Anything, mock.Anything).Return(nil, errors.New("db down"))
	require.ErrorContains(t, m.releaseC(), "db down")
}

// The row changes between the read and the write: it is read again.
func TestRelease_TheRowChangedMeanwhile(t *testing.T) {
	m := newReleaseMocks(t)
	m.readable()
	m.store.EXPECT().MoveBinding(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Once()
	m.store.EXPECT().MoveBinding(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Once()
	m.ivs.EXPECT().SwitchInterval(mock.Anything, "s1", mock.Anything).Return(nil).Once()
	require.NoError(t, m.releaseC())
}

// What the row or a newer interval says goes before the claims.
func TestRelease_WhatIsNotOpenedAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(m *releaseMocks)
		row    *string // the task the row moves to, nil when it stays
	}{
		"the session ended": {func(m *releaseMocks) { m.row.Closed = true }, new(string)},
		"the row is of a claim being stored": {func(m *releaseMocks) {
			id, newer := bson.NewObjectID(), bson.NewObjectID()
			m.row.TaskID, m.row.TaskKey, m.row.BindID = &id, "DEMO-9", &newer
		}, nil},
		"another held one is open": {func(m *releaseMocks) {
			m.own[2].To, m.own[1].To = &m.now, nil
		}, &[]string{"DEMO-2"}[0]},
	} {
		t.Run(name, func(t *testing.T) {
			m := newReleaseMocks(t)
			m.readable()
			tc.change(m)
			if tc.row != nil {
				m.store.EXPECT().MoveBinding(mock.Anything, m.row, mock.MatchedBy(func(b *model.Binding) bool {
					return b == nil && *tc.row == "" || b != nil && b.TaskKey == *tc.row
				}), m.now).Return(true, nil).Once()
			}
			if m.own[2].To == nil {
				m.ivs.EXPECT().SwitchInterval(mock.Anything, "s1", mock.MatchedBy(func(sw *model.IntervalSwitch) bool { return sw.Next == nil })).Return(nil).Once()
			}
			require.NoError(t, m.releaseC())
		})
	}
}

// The row is on A, C is released: the row moves, and that says nothing about when A was let go.
func TestRelease_OfATaskTheRowIsNotOnRecordsNoTime(t *testing.T) {
	m := newReleaseMocks(t)
	m.readable()
	m.row.TaskID, m.row.TaskKey, m.row.BindID = &m.a.ID, m.a.Key, m.own[0].BindID
	m.own[2].To = nil
	m.store.EXPECT().MoveBinding(mock.Anything, m.row, mock.Anything, time.Time{}).Return(true, nil).Once()
	m.ivs.EXPECT().SwitchInterval(mock.Anything, "s1", mock.Anything).Return(nil).Once()
	require.NoError(t, m.releaseC())
}

func (m *releaseMocks) event(t *testing.T) {
	t.Helper()
	m.store.EXPECT().ApplySession(mock.Anything, mock.MatchedBy(func(u *model.SessionUpdate) bool { return u.Bind == nil && !u.Unbind })).Return(nil).Once()
	m.store.EXPECT().InsertEvent(mock.Anything, mock.Anything).Return(nil).Once()
	_, err := m.svc.Ingest(m.ctx, &agentevent.IngestInput{Payload: hook("PostToolUse", "Bash", "")})
	require.NoError(t, err)
}

// The event read that the session is on C; then C was released and B goes on.
func TestRelease_AStaleEventDoesNotBindAgain(t *testing.T) {
	for name, reopened := range map[string]bool{"B is open": true, "B is not open yet": false} {
		t.Run(name, func(t *testing.T) {
			m := newReleaseMocks(t)
			m.readable()
			m.own[2].To = &m.now
			if reopened {
				b := m.own[1]
				b.From, b.To = model.StartAfter(m.now), nil
				m.own = append(m.own, b)
			}
			m.event(t)
		})
	}
}

// A binding whose interval was not stored gets it with the next event.
func TestTrackInterval_RepairsWhatIsHeld(t *testing.T) {
	m := newReleaseMocks(t)
	m.readable()
	m.c.Claim = m.b.Claim
	m.own = m.own[:2]
	m.ivs.EXPECT().SwitchInterval(mock.Anything, "s1", mock.MatchedBy(func(sw *model.IntervalSwitch) bool {
		return sw.End == nil && sw.Next.TaskID == m.c.ID && sw.Next.ID == *m.row.BindID && sw.From.Equal(m.now)
	})).Return(nil).Once()
	m.event(t)
}
