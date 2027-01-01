package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/spend/service"
)

// fakeHours is a store in memory. bad names a source it refuses, or "all".
type fakeHours struct {
	bad     string
	markErr error
	marks   map[string]model.Mark
	wrote   []string
}

func (f *fakeHours) Replace(_ context.Context, source string, _ []model.HourSpend) ([]bson.ObjectID, error) {
	if source == f.bad || f.bad == "all" {
		return nil, errors.New("refused")
	}
	f.wrote = append(f.wrote, source)
	return []bson.ObjectID{{1}}, nil
}

func (f *fakeHours) Projects(context.Context, []bson.ObjectID) (map[bson.ObjectID]bson.ObjectID, error) {
	return nil, nil
}

func (f *fakeHours) Mark(_ context.Context, kind string) (model.Mark, error) {
	return f.marks[kind], nil
}

func (f *fakeHours) SetMark(_ context.Context, kind string, m model.Mark) error {
	if f.markErr == nil {
		f.marks[kind] = m
	}
	return f.markErr
}

type changedSessions struct {
	list []eventmodel.ChangedSession
	err  error
}

func (f *changedSessions) UsageChanged(_ context.Context, from, until time.Time) ([]eventmodel.ChangedSession, error) {
	var out []eventmodel.ChangedSession
	for _, s := range f.list {
		if !s.At.Before(from) && (until.IsZero() || !s.At.After(until)) {
			out = append(out, s)
		}
	}
	return out, f.err
}

func (*changedSessions) HoursOfSession(context.Context, string) ([]eventmodel.TaskHour, error) {
	return nil, nil
}

type changedRuns []*runnermodel.Run

func (f changedRuns) CostChanged(_ context.Context, from, _ time.Time) ([]*runnermodel.Run, error) {
	if !from.IsZero() {
		return nil, nil
	}
	return f, nil
}

type silent struct{}

func (silent) SpendChanged(context.Context, string, bson.ObjectID) {}

func TestRollup_OneBadSourceStopsNothing(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	session := func(tenantID, id string, hour int) eventmodel.ChangedSession {
		return eventmodel.ChangedSession{TenantID: tenantID, SessionID: id, At: at.Add(time.Duration(hour) * time.Hour)}
	}
	sessions := &changedSessions{list: []eventmodel.ChangedSession{session("acme", "bad", 0), session("", "nobody", 1), session("other", "good", 2)}}
	store := &fakeHours{bad: "session:bad", marks: map[string]model.Mark{}}
	now := at.Add(3 * time.Hour)
	r := service.NewRollup(store, changedRuns{}, sessions, silent{}, zap.NewNop()).WithNow(func() time.Time { return now })
	pass := func(later time.Duration) []model.FailedSource {
		t.Helper()
		now = now.Add(later)
		require.NoError(t, r.Run(context.Background(), func() {}))
		return store.marks["sessions"].Failed
	}

	good := sessions.list[2]
	sessions.list = sessions.list[:2]
	require.Len(t, pass(0), 2)
	assert.Equal(t, 1, pass(30 * time.Second)[1].Tries, "the newest source waits as well")
	sessions.list = append(sessions.list, good)
	require.Len(t, pass(0), 2)
	assert.Equal(t, []string{"session:good"}, store.wrote)
	assert.Equal(t, sessions.list[2].At, store.marks["sessions"].At, "the mark goes on")

	assert.Equal(t, 1, pass(10 * time.Second)[0].Tries, "not yet")
	for range 100 {
		pass(time.Hour)
	}
	failed := pass(time.Hour)
	require.Len(t, failed, 2, "never given up")
	assert.Equal(t, now.Add(time.Hour), failed[0].Next)

	store.bad = "" // it works again: found although it is old
	require.Len(t, pass(time.Hour), 1)
	assert.Contains(t, store.wrote, "session:bad")

	sessions.list = sessions.list[2:] // the other one was deleted
	assert.Empty(t, pass(time.Hour))
}

// When everything fails the pass stops, and the mark stays before what has no
// place in the list, so nothing is lost.
func TestRollup_TooManyFailures(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	sessions := &changedSessions{}
	for i := range 510 {
		sessions.list = append(sessions.list, eventmodel.ChangedSession{TenantID: "acme", SessionID: fmt.Sprint(i), At: at.Add(time.Duration(i) * time.Hour)})
	}
	store := &fakeHours{bad: "all", marks: map[string]model.Mark{}}
	r := service.NewRollup(store, changedRuns{}, sessions, silent{}, zap.NewNop())
	require.ErrorContains(t, r.Run(context.Background(), func() {}), "500 sources failed")
	assert.Len(t, store.marks["sessions"].Failed, 500)
	assert.Equal(t, sessions.list[499].At, store.marks["sessions"].At)

	store.bad = "" // repaired
	r.WithNow(func() time.Time { return time.Now().Add(2 * time.Hour) })
	require.NoError(t, r.Run(context.Background(), func() {}))
	assert.Empty(t, store.marks["sessions"].Failed)
	assert.Len(t, store.wrote, 510)
}

type told struct{ n int }

func (a *told) SpendChanged(context.Context, string, bson.ObjectID) { a.n++ }

// A pass that is cut has announced the rows it wrote: the next one finds them unchanged.
func TestRollup_ACutPassAnnounces(t *testing.T) {
	list := []eventmodel.ChangedSession{{TenantID: "acme", SessionID: "a", At: time.Now()}, {TenantID: "acme", SessionID: "b", At: time.Now().Add(time.Second)}}
	pages := &told{}
	ctx, cancel := context.WithCancel(context.Background())
	r := service.NewRollup(&fakeHours{marks: map[string]model.Mark{}}, changedRuns{}, &changedSessions{list: list}, pages, zap.NewNop())
	require.ErrorIs(t, r.Run(ctx, cancel), context.Canceled)
	assert.Equal(t, 1, pages.n)
}

// halfWritten stores a part of the rows, then fails; cut, when set, ends the pass.
type halfWritten struct {
	*fakeHours
	cut func()
}

func (f halfWritten) Replace(context.Context, string, []model.HourSpend) ([]bson.ObjectID, error) {
	if f.cut != nil {
		f.cut()
	}
	return []bson.ObjectID{{1}}, errors.New("cut")
}

// Rows that were stored before a source failed are announced, also when the pass ends there.
func TestRollup_AnnouncesWhatAFailedSourceStored(t *testing.T) {
	for name, cutsPass := range map[string]bool{"the source failed": false, "the pass was cut": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := halfWritten{fakeHours: &fakeHours{marks: map[string]model.Mark{}}}
			if cutsPass {
				store.cut = cancel
			}
			pages := &told{}
			list := []eventmodel.ChangedSession{{TenantID: "acme", SessionID: "a", At: time.Now()}}
			err := service.NewRollup(store, changedRuns{}, &changedSessions{list: list}, pages, zap.NewNop()).Run(ctx, func() {})
			assert.Equal(t, cutsPass, errors.Is(err, context.Canceled))
			assert.Equal(t, 1, pages.n)
		})
	}
}

func TestRollup_OneKindDoesNotStopTheOther(t *testing.T) {
	store := &fakeHours{marks: map[string]model.Mark{}}
	runs := changedRuns{{ID: bson.NewObjectID(), TenantID: "acme", UpdatedAt: time.Now()}}
	r := service.NewRollup(store, runs, &changedSessions{err: errors.New("down")}, silent{}, zap.NewNop())
	require.ErrorContains(t, r.Run(context.Background(), func() {}), "down")
	assert.Len(t, store.wrote, 1)
}

// A database that is down fails the pass at the first source, with the mark as it was.
func TestRollup_StopsWhenTheMarkCannotBeStored(t *testing.T) {
	store := &fakeHours{bad: "session:a", markErr: errors.New("down"), marks: map[string]model.Mark{}}
	list := []eventmodel.ChangedSession{{TenantID: "acme", SessionID: "a", At: time.Now()}, {TenantID: "acme", SessionID: "b", At: time.Now().Add(time.Second)}}
	r := service.NewRollup(store, changedRuns{}, &changedSessions{list: list}, silent{}, zap.NewNop())
	require.ErrorContains(t, r.Run(context.Background(), func() {}), "down")
	assert.Empty(t, store.wrote)
	assert.Empty(t, store.marks)
}
