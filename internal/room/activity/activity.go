// Package activity answers "which sessions are active in this room" from
// the agent session data: the task intervals a claim_task opens, and the
// events the project's repo and folder rules route to a project. It is the
// glue between the rooms and the agentevent package; it decides nothing
// about joins, leaves or whether a session is open.
package activity

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Events is the part of the agent event storage the activity needs.
type Events interface {
	IntervalsForTask(ctx context.Context, taskID bson.ObjectID) ([]eventmodel.Interval, error)
	IntervalsForSession(ctx context.Context, sessionID string) ([]eventmodel.Interval, error)
	IntervalsForProject(ctx context.Context, projectKey string, since time.Time) ([]eventmodel.Interval, error)
	ProjectSessions(ctx context.Context, projectID bson.ObjectID, since time.Time, limit int) ([]eventmodel.ProjectSession, error)
	SessionProjects(ctx context.Context, sessionID string, since time.Time) ([]bson.ObjectID, error)
}

// TaskGetter loads a task by key (the task service: tenant and areas apply).
type TaskGetter interface {
	GetByKey(ctx context.Context, key string) (*taskmodel.Task, error)
}

// ProjectLister lists the projects visible to the caller.
type ProjectLister interface {
	List(ctx context.Context) ([]*projectmodel.Project, error)
}

// Activity implements room.Activity.
type Activity struct {
	Events   Events
	Tasks    TaskGetter
	Projects ProjectLister
}

var _ room.Activity = (*Activity)(nil)

// RoomSessions returns the sessions active in the room since the time.
// A task room: sessions with an interval on the task that is open or ended
// since then (Holds is true for an open one). A project room: sessions with
// such an interval on any task of the project, and sessions whose events
// the project's repo or folder rules caught since then.
func (a *Activity) RoomSessions(ctx context.Context, ref model.Ref, since time.Time) ([]model.Hit, error) {
	if ref.IsTask {
		t, err := a.Tasks.GetByKey(ctx, ref.Name)
		if err != nil {
			return nil, err
		}
		ivs, err := a.Events.IntervalsForTask(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		return intervalHits(ivs, since, func(*eventmodel.Interval) string { return ref.Name }, false), nil
	}
	ivs, err := a.Events.IntervalsForProject(ctx, ref.ProjectKey, since)
	if err != nil {
		return nil, err
	}
	hits := intervalHits(ivs, since, func(*eventmodel.Interval) string { return ref.Name }, false)
	id, ok, err := a.projectID(ctx, ref.ProjectKey)
	if err != nil || !ok {
		return hits, err
	}
	sessions, err := a.Events.ProjectSessions(ctx, id, since, agentevent.MaxProjectSessions)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		hits = append(hits, model.Hit{Session: sessions[i].SessionID, Room: ref.Name, Why: model.WhyWorkedInRepo})
	}
	return hits, nil
}

// SessionRooms returns the rooms the session is active in since the time:
// the room of every task it holds or held (and that task's project room),
// and the room of every project whose rules caught its events.
func (a *Activity) SessionRooms(ctx context.Context, session string, since time.Time) ([]model.Hit, error) {
	ivs, err := a.Events.IntervalsForSession(ctx, session)
	if err != nil {
		return nil, err
	}
	hits := intervalHits(ivs, since, func(iv *eventmodel.Interval) string { return iv.TaskKey }, true)
	ids, err := a.Events.SessionProjects(ctx, session, since)
	if err != nil || len(ids) == 0 {
		return hits, err
	}
	list, err := a.Projects.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		for _, id := range ids {
			if p.ID == id {
				hits = append(hits, model.Hit{Session: session, Room: strings.ToUpper(p.Key), Why: model.WhyWorkedInRepo})
			}
		}
	}
	return hits, nil
}

// intervalHits turns intervals that are open or ended since the time into
// hits. withProject adds the task's project room as a second hit, for the
// "which rooms" direction (the other direction already asks per project).
func intervalHits(ivs []eventmodel.Interval, since time.Time, roomOf func(*eventmodel.Interval) string, withProject bool) []model.Hit {
	var out []model.Hit
	for i := range ivs {
		iv := &ivs[i]
		if iv.To != nil && iv.To.Before(since) {
			continue
		}
		open := iv.To == nil
		out = append(out, model.Hit{Session: iv.SessionID, Room: roomOf(iv), Why: model.WhyHeldTask, Holds: open})
		if withProject {
			if key, _, ok := strings.Cut(iv.TaskKey, "-"); ok {
				out = append(out, model.Hit{Session: iv.SessionID, Room: strings.ToUpper(key), Why: model.WhyHeldTask})
			}
		}
	}
	return out
}

// projectID finds the visible project with the key.
func (a *Activity) projectID(ctx context.Context, key string) (bson.ObjectID, bool, error) {
	list, err := a.Projects.List(ctx)
	if err != nil {
		return bson.ObjectID{}, false, err
	}
	for _, p := range list {
		if strings.EqualFold(p.Key, key) {
			return p.ID, true, nil
		}
	}
	return bson.ObjectID{}, false, nil
}
