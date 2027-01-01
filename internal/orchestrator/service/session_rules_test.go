package service

import (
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

// sessionRules is a project with these settings, where the open sessions and what the
// events know of them are mocks.
type sessionRules struct {
	svc      *Service
	events   *mocks.Events
	sessions *svcmocks.Sessions
	now      time.Time
	task     *taskmodel.Task
}

func newSessionRules(t *testing.T, set model.Settings, open ...string) *sessionRules {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	store, events, sessions := mocks.NewStore(t), mocks.NewEvents(t), svcmocks.NewSessions(t)
	store.EXPECT().Get(mock.Anything, mock.Anything).Return(&set, nil).Maybe()
	rows := make([]orchestrator.Session, len(open))
	for i, id := range open {
		rows[i] = orchestrator.Session{ID: id}
	}
	sessions.EXPECT().OpenSessions(mock.Anything, mock.Anything).Return(rows, nil).Maybe()
	svc, err := New(&Config{
		Store: store, Events: events, Sessions: sessions, Facts: mocks.NewRunFacts(t), Tasks: svcmocks.NewTasks(t),
		Now: func() time.Time { return now }, Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	return &sessionRules{svc: svc, events: events, sessions: sessions, now: now, task: &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-2"}}
}

// A session can take the task when it is open in the project and its only work is that task.
func TestService_CanTake(t *testing.T) {
	for name, tc := range map[string]struct {
		session string
		free    []string // the sessions with no work but this task
		want    bool
	}{
		"its only work is this task": {session: "one", free: []string{"one"}, want: true},
		"it has other work":          {session: "one"},
		"not open in the project":    {session: "gone", free: []string{"gone"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSessionRules(t, model.Settings{}, "one")
			r.events.EXPECT().FreeBut(mock.Anything, []string{tc.session}, r.task.ID, r.now).Return(tc.free, nil).Maybe()
			got, err := r.svc.CanTake(t.Context(), r.task, tc.session)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// An author that is not open in the project, or a back with no author, is gone.
func TestService_Back_AuthorGone(t *testing.T) {
	for name, tc := range map[string]struct {
		known *model.Back
		sent  bool
		want  *model.Back
	}{
		"the author is open":     {known: &model.Back{SessionID: "one", State: model.AuthorFree}, want: &model.Back{SessionID: "one", State: model.AuthorFree}},
		"the author is not open": {known: &model.Back{SessionID: "two", State: model.AuthorBusy}, want: &model.Back{SessionID: "two", State: model.AuthorGone}},
		"a back with no author":  {sent: true, want: &model.Back{State: model.AuthorGone}},
		"no back at all":         {},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSessionRules(t, model.Settings{Sessions: []string{"one"}}, "one")
			rows := map[bson.ObjectID]*model.Back{}
			if tc.known != nil {
				rows[r.task.ID] = new(*tc.known)
			}
			r.events.EXPECT().Backs(mock.Anything, []bson.ObjectID{r.task.ID}, []string{"one"}, r.now).Return(rows, nil)
			r.events.EXPECT().SentBack(mock.Anything, r.task).Return(tc.sent, nil).Maybe()
			got, err := r.svc.Back(t.Context(), r.task)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// An assignment that its session has seen stays; one that nobody has seen may be taken away.
func TestService_MayWithdraw(t *testing.T) {
	for name, seen := range map[string]bool{"seen": true, "not seen": false} {
		t.Run(name, func(t *testing.T) {
			r := newSessionRules(t, model.Settings{Sessions: []string{"two"}}, "two")
			r.task.Assignment = &taskmodel.Assignment{SessionID: "one", ExpiresAt: r.now.Add(time.Hour)}
			r.events.EXPECT().Seen(mock.Anything, r.task.Assignment, []string{"two"}, r.now).Return(seen, nil)
			if seen {
				require.ErrorIs(t, r.svc.MayWithdraw(t.Context(), r.task), orchestrator.ErrSeen)
				return
			}
			r.events.EXPECT().Backs(mock.Anything, mock.Anything, mock.Anything, r.now).Return(nil, nil)
			r.events.EXPECT().SentBack(mock.Anything, r.task).Return(false, nil)
			require.NoError(t, r.svc.MayWithdraw(t.Context(), r.task))
		})
	}
}

// Reviews go to the reviewers, else to the sessions for tasks; tasks never to a reviewer;
// free sessions are the listed ids that are open and free.
func TestService_SessionLists(t *testing.T) {
	both := newSessionRules(t, model.Settings{Sessions: []string{"one"}, Reviewers: []string{"rev"}})
	got, err := both.svc.ReviewSessions(t.Context(), both.task.ProjectID)
	require.NoError(t, err)
	assert.Equal(t, []string{"rev"}, got)
	got, err = both.svc.TaskSessions(t.Context(), both.task.ProjectID)
	require.NoError(t, err)
	assert.Equal(t, []string{"one"}, got, "never a reviewer")

	tasksOnly := newSessionRules(t, model.Settings{Sessions: []string{"one"}})
	got, err = tasksOnly.svc.ReviewSessions(t.Context(), tasksOnly.task.ProjectID)
	require.NoError(t, err)
	assert.Equal(t, []string{"one"}, got)

	r := newSessionRules(t, model.Settings{}, "open-free", "open-busy", "open-unlisted")
	listed := []string{"open-free", "open-busy", "closed-free"}
	r.events.EXPECT().Free(mock.Anything, listed, r.now).Return([]string{"open-free", "closed-free"}, nil)
	free, err := r.svc.FreeSessions(t.Context(), r.task.ProjectID, listed)
	require.NoError(t, err)
	require.Len(t, free, 1)
	assert.Equal(t, "open-free", free[0].ID)
}
