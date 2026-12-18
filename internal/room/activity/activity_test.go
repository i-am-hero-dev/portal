package activity

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/room/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

type fakeEvents struct {
	taskIvs, sessionIvs, projectIvs []eventmodel.Interval
	routed                          []eventmodel.ProjectSession
	sessionProjects                 []bson.ObjectID
	gotSince                        time.Time
}

func (f *fakeEvents) IntervalsForTask(context.Context, bson.ObjectID) ([]eventmodel.Interval, error) {
	return f.taskIvs, nil
}

func (f *fakeEvents) IntervalsForSession(context.Context, string) ([]eventmodel.Interval, error) {
	return f.sessionIvs, nil
}

func (f *fakeEvents) IntervalsForProject(_ context.Context, _ string, since time.Time) ([]eventmodel.Interval, error) {
	f.gotSince = since
	return f.projectIvs, nil
}

func (f *fakeEvents) ProjectSessions(_ context.Context, _ bson.ObjectID, since time.Time, _ int) ([]eventmodel.ProjectSession, error) {
	f.gotSince = since
	return f.routed, nil
}

func (f *fakeEvents) SessionProjects(context.Context, string, time.Time) ([]bson.ObjectID, error) {
	return f.sessionProjects, nil
}

type fakeTasks struct{}

func (fakeTasks) GetByKey(_ context.Context, key string) (*taskmodel.Task, error) {
	return &taskmodel.Task{ID: bson.NewObjectID(), Key: key}, nil
}

type fakeProjects []*projectmodel.Project

func (f fakeProjects) List(context.Context) ([]*projectmodel.Project, error) { return f, nil }

func at(t time.Time) *time.Time { return &t }

var ctx = context.Background()

// A task room: an open interval holds the task, an interval that ended
// inside the window is a member that does not hold it, an older one is out.
func TestRoomSessions_TaskRoomWindowAndHolds(t *testing.T) {
	now := utc.Now()
	since := now.Add(-24 * time.Hour)
	ev := &fakeEvents{taskIvs: []eventmodel.Interval{
		{SessionID: "open", From: now.Add(-48 * time.Hour)},
		{SessionID: "recent", From: now.Add(-5 * time.Hour), To: at(now.Add(-time.Hour))},
		{SessionID: "old", From: now.Add(-50 * time.Hour), To: at(now.Add(-30 * time.Hour))},
	}}
	a := &Activity{Events: ev, Tasks: fakeTasks{}, Projects: fakeProjects{}}
	hits, err := a.RoomSessions(ctx, model.Ref{Name: "HERO-1", ProjectKey: "HERO", IsTask: true}, since)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, model.Hit{Session: "open", Room: "HERO-1", Why: model.WhyHeldTask, Holds: true}, hits[0])
	assert.Equal(t, "recent", hits[1].Session)
	assert.False(t, hits[1].Holds)
}

// A project room: tasks of the project and repo or folder routes both
// count, each with its own reason, and the window reaches the storage.
func TestRoomSessions_ProjectRoom(t *testing.T) {
	now := utc.Now()
	since := now.Add(-24 * time.Hour)
	pid := bson.NewObjectID()
	ev := &fakeEvents{
		projectIvs: []eventmodel.Interval{{SessionID: "holder", From: now.Add(-time.Hour)}},
		routed:     []eventmodel.ProjectSession{{SessionID: "worker"}},
	}
	a := &Activity{Events: ev, Tasks: fakeTasks{}, Projects: fakeProjects{{ID: pid, Key: "HERO"}}}
	hits, err := a.RoomSessions(ctx, model.Ref{Name: "HERO", ProjectKey: "HERO"}, since)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, model.WhyHeldTask, hits[0].Why)
	assert.Equal(t, model.WhyWorkedInRepo, hits[1].Why)
	assert.Equal(t, "worker", hits[1].Session)
	assert.Equal(t, since, ev.gotSince)

	// A project the token cannot see has no repo route hits, only intervals.
	b := &Activity{Events: ev, Tasks: fakeTasks{}, Projects: fakeProjects{}}
	hits, err = b.RoomSessions(ctx, model.Ref{Name: "HERO", ProjectKey: "HERO"}, since)
	require.NoError(t, err)
	assert.Len(t, hits, 1)
}

// From the session's side: a held task puts it in the task room and in the
// project room; a routed project adds its room; old intervals do not count.
func TestSessionRooms(t *testing.T) {
	now := utc.Now()
	pid := bson.NewObjectID()
	ev := &fakeEvents{
		sessionIvs: []eventmodel.Interval{
			{SessionID: "s", TaskKey: "HERO-7", From: now.Add(-time.Hour)},
			{SessionID: "s", TaskKey: "OLD-1", From: now.Add(-72 * time.Hour), To: at(now.Add(-48 * time.Hour))},
		},
		sessionProjects: []bson.ObjectID{pid},
	}
	a := &Activity{Events: ev, Tasks: fakeTasks{}, Projects: fakeProjects{{ID: pid, Key: "web"}}}
	hits, err := a.SessionRooms(ctx, "s", now.Add(-24*time.Hour))
	require.NoError(t, err)
	got := map[string]model.Why{}
	for _, h := range hits {
		got[h.Room] = h.Why
	}
	assert.Equal(t, map[string]model.Why{"HERO-7": model.WhyHeldTask, "HERO": model.WhyHeldTask, "WEB": model.WhyWorkedInRepo}, got)
}
