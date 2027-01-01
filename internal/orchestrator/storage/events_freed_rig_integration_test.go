//go:build integration

package storage_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
)

// freedLater moves the clock past the events, as the next look does.
const freedLater = 65 * time.Second

// freedRig reads the events as one look after the other does, and stores the runs that the
// reads of a later look depend on: what they were told, and whether they finished.
type freedRig struct {
	*handRig
	skip     time.Duration
	since    time.Time
	sessions []string
}

func newFreed(t *testing.T, sessions ...string) *freedRig {
	r := &freedRig{handRig: newHand(t), sessions: sessions}
	r.since = r.now.Add(-2 * time.Second)
	r.skip = freedLater
	return r
}

func (r *freedRig) at() time.Time { return r.now.Add(r.skip) }

func (r *freedRig) events(until time.Time) []model.Event {
	r.t.Helper()
	events, err := r.handRig.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Sessions: r.sessions, Since: r.since, Until: until})
	require.NoError(r.t, err)
	return events
}

// ran stores a run that read up to through, with what its message would name.
func (r *freedRig) ran(events []model.Event, through time.Time, state string) {
	r.t.Helper()
	log := &model.Log{Kept: true}
	for i := range events {
		e := &events[i]
		why := model.Reason{Kind: e.Kind, TaskKey: e.TaskKey}
		if e.Kind == model.EventStuck || e.Kind == model.EventIdle {
			why.Who = e.SessionID
		}
		log.Woke = append(log.Woke, why)
		if e.Kind == model.EventReady && !e.FreeAfter.IsZero() && e.Unheld && e.Undecided == nil {
			log.Told = append(log.Told, model.Told{TaskKey: e.TaskKey, After: e.FreeAfter})
		}
	}
	id := bson.NewObjectID()
	require.NoError(r.t, storage.New(r.ses).AddRun(r.ctx, &model.Run{ProjectID: r.project, RunID: id, Role: model.RoleOrchestrator, At: through, Through: through, Log: log}))
	row := bson.M{"_id": id, "tenantID": r.tenant, "state": state}
	if state == "cleaned" {
		row["exitCode"], row["sessionHigh"] = 0, 3
	}
	r.insert("agent_runs", row)
}

// noisy are the events that start a run.
func noisy(events []model.Event) []model.Event {
	return slices.DeleteFunc(slices.Clone(events), func(e model.Event) bool { return e.Silent("DEMO-1") })
}

// look reads the events; a run that they start finishes its turn.
func (r *freedRig) look() []model.Event {
	r.t.Helper()
	until := r.at().Add(-2 * time.Second)
	events := r.events(until)
	if len(noisy(events)) > 0 {
		r.ran(events, until, "cleaned")
		r.since = until
	}
	return events
}

// lost is a look whose run does not finish.
func (r *freedRig) lost() []model.Event {
	r.t.Helper()
	until := r.at().Add(-2 * time.Second)
	events := r.events(until)
	require.NotEmpty(r.t, noisy(events))
	r.ran(events, until, "failed")
	return events
}

// next starts a run for another reason and says how often it was told that DEMO-81 can be started.
func (r *freedRig) next(key string) int {
	r.t.Helper()
	r.review(key)
	r.skip += freedLater
	return canStart(r.look(), "DEMO-81")
}

func canStart(events []model.Event, key string) (n int) {
	for i := range events {
		if e := &events[i]; e.Kind == model.EventReady && e.TaskKey == key && e.Undecided == nil {
			n++
		}
	}
	return n
}

func freedFind(events []model.Event, kind model.EventKind, key string) *model.Event {
	if i := slices.IndexFunc(events, func(e model.Event) bool { return e.Kind == kind && e.TaskKey == key }); i >= 0 {
		return &events[i]
	}
	return nil
}

// review stores a task that was handed over now.
func (r *freedRig) review(key string) {
	r.stepped(key, taskmodel.StatusInProgress, taskmodel.StatusReview, "bob")
}

// stepped stores a task that changed its status now.
func (r *freedRig) stepped(key, from, to, by string) *taskmodel.Task {
	at := r.at()
	return r.put(key, to, "", func(k *taskmodel.Task) {
		k.CreatedAt = at.Add(-24 * time.Hour)
		k.StatusHistory = []taskmodel.StatusChange{{From: from, To: to, ChangedBy: by, ChangedAt: at}}
	})
}
