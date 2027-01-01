//go:build integration

package storage_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/handout"
	handmocks "iamhero.dev/internal/orchestrator/handout/mocks"
	"iamhero.dev/internal/task/endcause"
	taskmodel "iamhero.dev/internal/task/model"
	readmocks "iamhero.dev/internal/task/readfirst/mocks"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/utc"
)

// sendRig hands out one back with the stores of the assignment and of the message.
type sendRig struct {
	*handRig
	hands    *handout.Hands
	messages *msgstore.Mongo
	tasks    *taskstore.MongoStorage
	task     *taskmodel.Task
}

func newSend(t *testing.T, sessions ...string) *sendRig {
	r := &sendRig{handRig: newHand(t)}
	r.tasks = taskstore.NewMongoStorage(r.ses, zap.NewNop())
	r.messages = msgstore.New(r.ses)
	require.NoError(t, r.messages.EnsureIndexes(context.Background()))
	for _, id := range sessions {
		r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": id, "channelSeenAt": utc.Now(), "lastEventAt": utc.Now()})
	}
	messages, err := msgsvc.New(msgsvc.Config{Storage: r.messages, Tasks: r.tasks, Sessions: eventstore.NewMongoStorage(r.ses), Logger: zap.NewNop()})
	require.NoError(t, err)
	events := eventmocks.NewPublisher(t)
	events.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	handoffs := tasksvc.NewHandoffService(r.tasks, taskstore.NewCommentMongoStorage(r.ses, zap.NewNop()), events, endcause.Hold{Messages: r.messages}, zap.NewNop())
	tasks, comments := readmocks.NewTasks(t), handmocks.NewComments(t)
	tasks.EXPECT().GetByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id string) (*taskmodel.Task, error) {
		oid, err := bson.ObjectIDFromHex(id)
		if err != nil {
			return nil, err
		}
		return r.tasks.FindByID(ctx, oid)
	}).Maybe()
	comments.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	r.hands = &handout.Hands{Sessions: handmocks.NewSessions(t), Limits: handmocks.NewLimits(t), Assignments: handoffs,
		Messages: messages, Stored: r.messages, Tasks: tasks, Comments: comments, Logger: zap.NewNop()}
	r.task = r.put("DEMO-81", taskmodel.StatusInProgress, "", nil)
	return r
}

func (r *sendRig) sent(session string) int {
	r.t.Helper()
	rows, err := r.messages.RecentForSession(r.ctx, session, 20)
	require.NoError(r.t, err)
	return len(rows)
}

// atOnce runs each of the looks in its own goroutine, all let go together.
func atOnce(n int, look func(i int) error) []error {
	var wg sync.WaitGroup
	start, errs := make(chan struct{}), make([]error, n)
	for i := range errs {
		wg.Go(func() {
			<-start
			errs[i] = look(i)
		})
	}
	close(start)
	wg.Wait()
	return errs
}

// Looks of the same moment reserve a session and give the back: one message. With one
// session the reservation decides, with two the condition of the assignment as well.
func TestHandOut_LooksAtOnceSendOneMessage(t *testing.T) {
	for name, sessions := range map[string][]string{"one session": {"one"}, "two sessions": {"one", "two"}} {
		t.Run(name, func(t *testing.T) {
			r := newSend(t, sessions...)
			errs := atOnce(8, func(i int) error {
				session, at, read := sessions[i%len(sessions)], utc.Now(), *r.task
				took, err := r.events.ReserveSession(r.ctx, session, bson.NewObjectID(), at.Add(time.Minute), at)
				if err != nil || !took {
					return err
				}
				u := orchestrator.UnheldBack{Task: &read, Verdict: bson.NewObjectID(), Tries: map[string]int{}}
				return r.hands.Give(r.ctx, &orchestrator.HandOut{UnheldBack: &u, SessionID: session, For: time.Hour})
			})
			for _, err := range errs {
				if err != nil && !errors.Is(err, orchestrator.ErrTakenMeanwhile) {
					require.NoError(t, err)
				}
			}
			total := 0
			for _, s := range sessions {
				total += r.sent(s)
			}
			assert.Equal(t, 1, total)
			got, err := r.tasks.FindByID(r.ctx, r.task.ID)
			require.NoError(t, err)
			require.NotNil(t, got.Assignment)
			assert.Equal(t, 1, r.sent(got.Assignment.SessionID), "the message is of the session that has it")
		})
	}
}

// An assignment whose message is not stored is sent by every look that sees it: one message.
func TestHandOut_UnsentSentAtOnceIsStoredOnce(t *testing.T) {
	r := newSend(t, "one")
	r.change(r.task, bson.M{"assignment": taskmodel.Assignment{
		ID: bson.NewObjectID(), SessionID: "one", MessageID: bson.NewObjectID().Hex(), AssignedAt: utc.Now(), ExpiresAt: utc.Now().Add(time.Hour),
	}})
	read, err := r.tasks.FindByID(r.ctx, r.task.ID)
	require.NoError(t, err)
	errs := atOnce(8, func(int) error {
		task := *read
		return r.hands.Send(r.ctx, &orchestrator.UnheldBack{Task: &task, Unsent: true})
	})
	require.NoError(t, errors.Join(errs...))
	assert.Equal(t, 1, r.sent("one"))
}
