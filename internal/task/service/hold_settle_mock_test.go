package service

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

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Settling moves the task to hold while something it waits for stands and back to where
// it was when nothing does; that is no move of the workflow.
func TestSettleHold(t *testing.T) {
	now := utc.Now()
	soon, later := now.Add(time.Hour), now.Add(48*time.Hour)
	waits := &task.Held{Reasons: []model.HeldReason{{Kind: model.HeldTask, Ref: "HOME-1"}, {Kind: model.HeldOther, Until: &later}, {Kind: model.HeldWindow, Until: &soon}}}
	for name, c := range map[string]struct {
		status, from string
		held         *task.Held
		want, back   string
		moved        bool
		logged       string
	}{
		"it waits":                  {model.StatusReview, "", waits, model.StatusHold, model.StatusReview, true, "a task of another project"},
		"what it waited for is in":  {model.StatusHold, model.StatusReview, nil, model.StatusReview, "", true, ""},
		"only a review wait":        {model.StatusReview, "", &task.Held{}, model.StatusReview, "", false, ""},
		"it waits already":          {model.StatusHold, model.StatusTodo, waits, model.StatusHold, model.StatusTodo, false, ""},
		"a closed task":             {model.StatusDone, "", waits, model.StatusDone, "", false, ""},
		"hold without a way back":   {model.StatusHold, "", nil, model.StatusHold, "", false, ""},
		"nothing stands, not held ": {model.StatusTodo, "", nil, model.StatusTodo, "", false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tk := &model.Task{ID: bson.NewObjectID(), TenantID: "tenant-1", Key: "DEMO-1", Status: c.status, HeldFrom: c.from}
			st, holds, timer, pub := mocks.NewStorage(t), mocks.NewHolds(t), mocks.NewHoldTimer(t), eventmocks.NewPublisher(t)
			st.EXPECT().FindByID(mock.Anything, tk.ID).Return(tk, nil)
			held := map[bson.ObjectID]*task.Held{}
			if c.held != nil {
				held[tk.ID] = c.held
				if len(c.held.Reasons) > 0 && c.from != "" || c.moved {
					timer.EXPECT().HoldEnds(mock.Anything, "tenant-1", tk.ID, soon).Return(nil).Once()
				} else if len(c.held.Reasons) > 0 {
					timer.EXPECT().HoldEnds(mock.Anything, "tenant-1", tk.ID, soon).Return(errors.New("no worker")).Once()
				}
			}
			holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(held, nil).Maybe()
			if c.moved {
				st.EXPECT().Update(mock.Anything, tk).Return(nil).Once()
				pub.EXPECT().Publish(mock.Anything, mock.MatchedBy(func(e *eventmodel.Event) bool { return e.EventType == "task.updated" })).Return(nil).Once()
			}
			s := &TaskService{storage: st, holds: holds, holdTimer: timer, publisher: pub, log: zap.NewNop()}

			got, err := s.SettleHold(testCtx(), tk.ID)
			require.NoError(t, err)
			assert.Equal(t, c.want, got.Status)
			assert.Equal(t, c.back, got.HeldFrom)
			assert.Empty(t, got.StatusHistory)
			if !c.moved {
				assert.Empty(t, got.HeldLog)
				return
			}
			require.Len(t, got.HeldLog, 1)
			assert.Equal(t, c.logged, got.HeldLog[0].Text)
			assert.Equal(t, c.held == nil, got.HeldLog[0].Ended)
		})
	}
}

// holdStore is the task storage with the queries that find what may wait.
type holdStore struct {
	*mocks.Storage
	*mocks.HoldReader
}

// An event settles its task and those that wait for it; a deleted project settles every
// task on hold, and the start of the hub every task that may be, whatever one of them says.
func TestHoldEvents_SettleWhatMayHaveChanged(t *testing.T) {
	a, b := bson.NewObjectID(), bson.NewObjectID()
	data := func(id string) []byte { return []byte(`{"id":"` + id + `"}`) }
	for name, c := range map[string]struct {
		event   *eventmodel.Event
		expect  func(*mocks.HoldReader)
		settled []bson.ObjectID
		fails   bool
	}{
		"an event of a task": {
			event: &eventmodel.Event{EventType: "task.updated", TenantID: "tenant-1", Data: data(a.Hex())},
			expect: func(r *mocks.HoldReader) {
				r.EXPECT().FindWaitingFor(mock.Anything, a).Return([]bson.ObjectID{b}, nil).Once()
			}, settled: []bson.ObjectID{a, b},
		},
		"a review that counts for less": {
			event:   &eventmodel.Event{EventType: ReviewMarked, TenantID: "tenant-1", Data: []byte(`{"taskID":"` + a.Hex() + `"}`)},
			expect:  func(r *mocks.HoldReader) { r.EXPECT().FindWaitingFor(mock.Anything, a).Return(nil, nil).Once() },
			settled: []bson.ObjectID{a},
		},
		"a deleted project": {
			event: &eventmodel.Event{EventType: ProjectDeleted, TenantID: "tenant-1", Data: data(bson.NewObjectID().Hex())},
			expect: func(r *mocks.HoldReader) {
				r.EXPECT().FindAllHeld(mock.Anything).Return([]bson.ObjectID{b}, nil).Once()
			},
			settled: []bson.ObjectID{b},
		},
		"an event about no task": {event: &eventmodel.Event{EventType: "inbox.created", TenantID: "tenant-1", Data: data("x")}},
		"the start of the hub": {expect: func(r *mocks.HoldReader) {
			r.EXPECT().FindMayBeHeldAnywhere(mock.Anything).Return([]*model.Task{{ID: a, TenantID: "tenant-1"}, {ID: b, TenantID: "tenant-2"}}, nil).Once()
		}, settled: []bson.ObjectID{a, b}, fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			st := holdStore{mocks.NewStorage(t), mocks.NewHoldReader(t)}
			if c.expect != nil {
				c.expect(st.HoldReader)
			}
			for i, id := range c.settled {
				var err error
				if c.fails && i == 0 {
					err = errors.New("unreadable")
				}
				st.Storage.EXPECT().FindByID(mock.Anything, id).Return(&model.Task{ID: id, Status: model.StatusTodo}, err).Once()
			}
			holds := mocks.NewHolds(t)
			holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
			s := &TaskService{storage: st, holds: holds, log: zap.NewNop()}

			var err error
			if c.event != nil {
				err = s.OnHoldEvent(context.Background(), c.event)
			} else {
				err = s.SettleHolds(context.Background())
			}
			assert.Equal(t, c.fails, err != nil, "%v", err)
		})
	}
}
