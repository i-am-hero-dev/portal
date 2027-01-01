//go:build orchestratoreval || realmodel

package orchestrator_test

import (
	"strconv"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// scene is what is stored about the project Work when a run starts. A test fills it, then
// calls start: the mocks of the storage answer with it.
type scene struct {
	project bson.ObjectID
	goal    *seeded // WORK-1
	tasks   []*seeded
	set     orchmodel.Settings
	open    []orchestrator.Session    // the sessions that are open in the project
	free    []string                  // those of them that could take a task
	events  []orchmodel.Event         // what happened since the orchestrator was turned on
	nobody  []orchestrator.Unassigned // the first in line first
	hosted  bool                      // a runner hosts Codex reviews
}

func newScene() *scene {
	s := &scene{project: bson.NewObjectID()}
	s.goal = s.task("work task", taskmodel.PriorityMedium)
	s.set = orchmodel.Settings{
		TenantID: "u1", OwnerID: "u1", ProjectID: s.project, On: true, OnAt: utc.Now().Add(-5 * time.Minute), Goal: s.goal.key,
		Executors: 2, DailyUSD: 5, Heartbeat: 60,
	}
	return s
}

// seeded is one task that the storage has. What a run writes to it is read back from it.
type seeded struct {
	id  bson.ObjectID
	key string

	mu       sync.Mutex
	stored   taskmodel.Task
	comments []*taskmodel.Comment // the oldest first
}

// task is a task of the project that nobody has.
func (s *scene) task(title, priority string) *seeded {
	n, now := len(s.tasks)+1, utc.Now()
	k := &seeded{id: bson.NewObjectID(), key: "WORK-" + strconv.Itoa(n)}
	k.stored = taskmodel.Task{
		ID: k.id, TenantID: "u1", ProjectID: s.project, Key: k.key, Number: int64(n), Title: title, Priority: priority, Status: taskmodel.StatusTodo, Type: "chore",
		CreatedBy: &taskmodel.Creator{ID: "u1", Type: string(actor.TypeUser)}, CreatedAt: now, UpdatedAt: now, LastStatusChangeAt: &now,
	}
	if n > 1 {
		k.stored.Description = "Invented for a test. " + title + " in the demo shop: the cause is known and one file has to change."
	}
	s.tasks = append(s.tasks, k)
	return k
}

// now is a copy, as each read of a storage gives one.
func (k *seeded) now() *taskmodel.Task {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := k.stored
	return &out
}

func (k *seeded) change(f func(*taskmodel.Task)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	f(&k.stored)
}

func (k *seeded) said() []*taskmodel.Comment {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]*taskmodel.Comment(nil), k.comments...)
}

func (k *seeded) say(c *taskmodel.Comment) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.comments = append(k.comments, c)
}

func actorOf(session string) string { return "tok-" + session }

// claimed has the session work on the task, or wait for something on it.
func (k *seeded) claimed(session, waitsFor string) *seeded {
	now := utc.Now()
	who := taskmodel.StatusChange{From: taskmodel.StatusTodo, To: taskmodel.StatusInProgress, ChangedBy: actorOf(session), ActorType: string(actor.TypeAgent), ActorName: "work agent · session " + session, ChangedAt: now}
	c := &taskmodel.Claim{ActorID: who.ChangedBy, ActorType: who.ActorType, ActorName: who.ActorName, OwnerID: "u1", ClaimedAt: now, ExpiresAt: now.Add(10 * time.Hour)}
	if waitsFor != "" {
		c.Waits = &taskmodel.ClaimWait{For: waitsFor, At: now}
	}
	k.change(func(t *taskmodel.Task) {
		t.Status, t.Claim, t.StatusHistory = taskmodel.StatusInProgress, c, []taskmodel.StatusChange{who}
	})
	return k
}

// waiting are the tasks that can be started and that nobody has, the first in line first.
func (s *scene) waiting(tasks ...*seeded) {
	for _, k := range tasks {
		s.nobody = append(s.nobody, orchestrator.Unassigned{TaskKey: k.key, Priority: k.now().Priority})
	}
}

// ready: the tasks became free to start a while ago, which no run was told of yet.
func (s *scene) ready(tasks ...*seeded) {
	for _, k := range tasks {
		s.events = append(s.events, orchmodel.Event{Kind: orchmodel.EventReady, At: utc.Now().Add(-65 * time.Second), TaskKey: k.key, Status: taskmodel.StatusTodo, Unheld: true})
	}
}
