package service

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// handRig is a look at a project whose store, events and hand-outs are mocks. The fields are
// what those answer: the queries and conditional writes behind them are tested in storage.
type handRig struct {
	t   *testing.T
	svc *Service
	set *model.Settings
	now time.Time

	backs  []orchestrator.UnheldBack // what UnheldBacks reads
	unsent []orchestrator.UnheldBack // what UnsentWork reads
	work   []taskmodel.Task          // what Startable reads
	scans  int                       // how often it did
	asked  []*taskmodel.Task         // the critical tasks that CriticalOpen asks about

	events *mocks.Events // cases state its Free and FreeBut answers, see hand_mock_free_test.go
	out    *mocks.HandOuts

	elsewhere map[string]bool        // sessions that another look keeps
	notReady  map[bson.ObjectID]bool // tasks that cannot be started as read now
	critical  bool                   // a step of a critical task has nobody
	paused    map[string]bool        // sessions that gave handed-out work back
	goal      map[bson.ObjectID]bool // what Subtree and InSubtree read

	trees int             // reads of the whole goal
	walks []bson.ObjectID // the tasks whose parents were read

	backsErr, criticalErr, sayErr error

	steps    map[bson.ObjectID]orchestrator.Step // what Steps reads
	pulls    int                                 // what OpenPulls counts
	pullsErr error

	declined    []orchestrator.Declined // what Declined reads
	declinedErr error
	decline     func(d *orchestrator.Declined) error // nil: every assignment ends

	// mayStart, give and send replace the answers of the hand-outs. between runs after the
	// check before the write and before the check after it.
	mayStart func(t *taskmodel.Task) error
	held     error // what Held answers for every task
	give     func(ctx context.Context, h *orchestrator.HandOut) error
	send     func(ctx context.Context, u *orchestrator.UnheldBack) error
	between  func(session string)

	mu       sync.Mutex
	given    []orchestrator.HandOut // the hand-outs that took
	sent     []string               // "session:key" of the messages sent anew
	said     []string               // "key:reason text"
	reserved []string
	looks    []bson.ObjectID // of each reservation
	ended    []bson.ObjectID // of each EndLook
	went     int             // looks that went on to the question of a run
	kept     []string        // why no run started, as written
}

// newHand is a project with these sessions listed for tasks, all of them open and free.
func newHand(t *testing.T, sessions ...string) *handRig {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	r := &handRig{t: t, now: now, elsewhere: map[string]bool{}, paused: map[string]bool{}, notReady: map[bson.ObjectID]bool{}, steps: map[bson.ObjectID]orchestrator.Step{}}
	r.set = &model.Settings{ProjectID: bson.NewObjectID(), On: true, Goal: "DEMO-1", Sessions: sessions, Heartbeat: 60, OwnerID: "alice", OnAt: now.Add(-time.Hour), CheckedAt: now}
	store, events, out := mocks.NewStore(t), mocks.NewEvents(t), mocks.NewHandOuts(t)
	r.events, r.out = events, out
	// A retry asks whether its session is open still; the keys refuse nobody.
	out.EXPECT().Open(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(allOf).Maybe()
	out.EXPECT().MayReview(mock.Anything, mock.Anything).RunAndReturn(everyKey).Maybe()
	r.reads(store, events)
	events.EXPECT().Steps(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, []*taskmodel.Task) (map[bson.ObjectID]orchestrator.Step, error) {
		return r.steps, nil
	}).Maybe()
	events.EXPECT().OpenPulls(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) (int, error) {
		return r.pulls, r.pullsErr
	}).Maybe()
	r.hands(events, out)
	var err error
	r.svc, err = New(&Config{
		Store: store, Events: events, HandOuts: out, Facts: mocks.NewRunFacts(t), Tasks: svcmocks.NewTasks(t), Sessions: svcmocks.NewSessions(t),
		Now: func() time.Time { return r.now }, Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	return r
}

// reads are the mocks of a look around the hand-out: nothing happened and nothing is due.
func (r *handRig) reads(store *mocks.Store, events *mocks.Events) {
	store.EXPECT().OwnRuns(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	store.EXPECT().SetNotStarted(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, why string) error {
		r.kept = append(r.kept, why)
		return nil
	}).Maybe()
	events.EXPECT().Declined(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID, time.Duration, time.Time) ([]orchestrator.Declined, time.Time, error) {
		return r.declined, time.Time{}, r.declinedErr
	}).Maybe()
	events.EXPECT().Between(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *orchestrator.EventQuery) ([]model.Event, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.went++
		return nil, nil
	}).Maybe()
	events.EXPECT().NextDue(mock.Anything, mock.Anything, mock.Anything).Return(time.Time{}, nil).Maybe()
}

// look is one look of the orchestrator at the project.
func (r *handRig) look() Next {
	r.t.Helper()
	next, err := r.svc.startIfDue(context.Background(), &orchestrator.State{Settings: r.set, At: r.now}, r.now)
	require.NoError(r.t, err)
	return next
}

// takers are "session:key" of the hand-outs that took, in order.
func (r *handRig) takers() []string {
	var out []string
	for _, h := range r.given {
		out = append(out, h.SessionID+":"+h.Task.Key)
	}
	return out
}

func (r *handRig) reasons(k *taskmodel.Task) []string {
	var out []string
	for _, s := range r.said {
		if text, ok := strings.CutPrefix(s, k.Key+":"); ok {
			out = append(out, text)
		}
	}
	return out
}

// reason asserts that the one reason written on k has this text.
func (r *handRig) reason(k *taskmodel.Task, part string) {
	r.t.Helper()
	all := r.reasons(k)
	require.Len(r.t, all, 1, k.Key)
	assert.Contains(r.t, all[0], part)
}

// soon asserts that the next look is within d.
func (r *handRig) soon(next Next, d time.Duration) {
	r.t.Helper()
	assert.True(r.t, next.At.After(r.now), "a time to look again")
	assert.LessOrEqual(r.t, next.At.Sub(r.now), d)
}

// startable is a task in progress that nobody has, added to what Startable reads.
func (r *handRig) startable(key, priority string) *taskmodel.Task {
	k := r.task(key, priority)
	r.work = append(r.work, *k)
	return k
}

func (r *handRig) task(key, priority string) *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: r.set.ProjectID, Key: key, Priority: priority, Status: taskmodel.StatusInProgress, CreatedAt: r.now.Add(-time.Minute)}
}

// back is a task that a review sent back and nobody has, added to what UnheldBacks reads.
// author "" = nobody knows who wrote the commit; with one, it is free.
func (r *handRig) back(key, priority, author string) orchestrator.UnheldBack {
	at := r.now.Add(time.Duration(len(r.backs))*time.Second - time.Minute)
	u := orchestrator.UnheldBack{Task: r.task(key, priority), Verdict: bson.NewObjectIDFromTimestamp(at), At: at, Tries: map[string]int{}}
	if author != "" {
		u.Author = &model.Back{SessionID: author, State: model.AuthorFree}
	}
	r.backs = append(r.backs, u)
	return u
}

// cutOff makes the back one whose assignment to session is stored and whose message is not.
func (r *handRig) cutOff(i int, session string) *taskmodel.Assignment {
	a := &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: session, AssignedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}
	r.backs[i].Task.Assignment, r.backs[i].Unsent = a, true
	return a
}

// lost is work assigned to the session whose message was not stored.
func (r *handRig) lost(key, priority, session string) *taskmodel.Task {
	k := r.task(key, priority)
	k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: session, Note: orchestrator.WorkNote, AssignedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}
	r.unsent = append(r.unsent, orchestrator.UnheldBack{Task: k, Work: true, Unsent: true, At: r.now})
	return k
}

// unheld returns a copy of what UnheldBacks reads now: the hand-out changes what it gets.
func (r *handRig) unheld() []orchestrator.UnheldBack {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.backs)
}

func allOf(_ context.Context, _ bson.ObjectID, ids []string) ([]string, error) { return ids, nil }

func everyKey(_ context.Context, ids []string) ([]string, error) { return ids, nil }
