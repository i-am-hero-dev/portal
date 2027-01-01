package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/gtd"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func heldInProgress(claim *model.Claim) *model.Task {
	return &model.Task{
		ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), TenantID: "tenant-1", Key: "DEMO-1",
		Title: "t", Status: model.StatusHold, HeldFrom: model.StatusInProgress, Claim: claim,
		HeldBy: &model.HeldReason{Kind: model.HeldOther, Text: "a part"},
	}
}

func claimUntil(in time.Duration) *model.Claim {
	return &model.Claim{ActorID: "tok#s1", ExpiresAt: utc.Now().Add(in)}
}

// stores answers reads with copies of tk and keeps what is written.
func stores(t *testing.T, tk *model.Task) *mocks.Storage {
	st := mocks.NewStorage(t)
	st.EXPECT().FindByID(mock.Anything, tk.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Task, error) {
		cp := *tk
		return &cp, nil
	})
	return st
}

// todoProject has the default workflow, unless statuses names another.
func todoProject(t *testing.T, tk *model.Task, statuses ...string) *projectmocks.Storage {
	p := &projectmodel.Project{ID: tk.ProjectID}
	if len(statuses) > 0 {
		p.Settings.StatusWorkflow = &model.StatusWorkflow{Statuses: statuses}
	}
	projects := projectmocks.NewStorage(t)
	projects.EXPECT().FindByID(mock.Anything, tk.ProjectID).Return(p, nil).Maybe()
	return projects
}

func settling(t *testing.T, st *mocks.Storage, projects *projectmocks.Storage) *TaskService {
	holds, pub := mocks.NewHolds(t), eventmocks.NewPublisher(t)
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(nil, nil)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)
	svc, _ := newTestService(t, st, projects)
	svc.publisher, svc.holds = pub, holds
	return svc
}

func TestSettleHold_NobodyHoldsIt(t *testing.T) {
	sentBack := []model.StatusChange{{From: model.StatusReview, To: model.StatusInProgress, SentBackAt: "abc1234"}}
	for name, c := range map[string]struct {
		claim    *model.Claim
		history  []model.StatusChange
		statuses []string
		stands   bool
		want     string
	}{
		"no claim":                     {want: model.StatusTodo},
		"the claim ran out":            {claim: claimUntil(-time.Minute), want: model.StatusTodo},
		"a live claim":                 {claim: claimUntil(time.Hour), want: model.StatusInProgress},
		"a back reopened a done task":  {history: []model.StatusChange{{From: model.StatusDone, To: model.StatusInProgress, SentBackAt: "abc1234"}}, stands: true, want: model.StatusInProgress},
		"a back or a conflict stands":  {history: sentBack, stands: true, want: model.StatusInProgress},
		"a back that no longer stands": {history: sentBack, want: model.StatusTodo},
		"CI or a conflict after an ok": {history: []model.StatusChange{{From: model.StatusReview, To: model.StatusInProgress, MovedFor: "red"}}, want: model.StatusTodo},
		"returned from review by hand": {history: []model.StatusChange{{From: model.StatusReview, To: model.StatusInProgress}}, want: model.StatusTodo},
		"a workflow without todo":      {statuses: []string{"backlog", model.StatusInProgress, model.StatusDone}, want: model.StatusInProgress},
	} {
		t.Run(name, func(t *testing.T) {
			tk := heldInProgress(c.claim)
			tk.StatusHistory = c.history
			st := stores(t, tk)
			backs := mocks.NewSentBacks(t)
			backs.EXPECT().SentBack(mock.Anything, mock.MatchedBy(func(k *model.Task) bool { return k.ID == tk.ID })).Return(c.stands, nil).Maybe()
			st.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *model.Task) error {
				assert.Equal(t, c.want == model.StatusTodo, in.PendingClaim != nil, "the move holds only while no claim does")
				*tk = *in
				return nil
			}).Once()

			svc := settling(t, st, todoProject(t, tk, c.statuses...))
			svc.SetSentBacks(backs)
			got, err := svc.SettleHold(testCtx(), tk.ID)

			require.NoError(t, err)
			assert.Equal(t, c.want, got.Status)
			require.Len(t, got.HeldLog, 1)
			assert.True(t, got.HeldLog[0].Ended)
			if c.want != model.StatusTodo {
				assert.Empty(t, got.HeldLog[0].Text)
				assert.Equal(t, c.history, got.StatusHistory)
				return
			}
			assert.Equal(t, "back to todo: nobody holds it", got.HeldLog[0].Text)
			require.Len(t, got.StatusHistory, len(c.history)+1)
			last := got.StatusHistory[len(c.history)]
			assert.Equal(t, [2]string{model.StatusInProgress, model.StatusTodo}, [2]string{last.From, last.To})
		})
	}
}

// The awaited task closes: the task is then in the list of available ones.
func TestHoldEvent_AnUnheldTaskIsAvailableAgain(t *testing.T) {
	awaited := bson.NewObjectID()
	tk := heldInProgress(nil)
	tk.HeldBy = &model.HeldReason{Kind: model.HeldTask, Ref: "DEMO-2", TaskID: awaited}
	st := holdStore{stores(t, tk), mocks.NewHoldReader(t)}
	st.HoldReader.EXPECT().FindWaitingFor(mock.Anything, awaited).Return([]bson.ObjectID{tk.ID}, nil).Once()
	st.Storage.EXPECT().FindByID(mock.Anything, awaited).Return(&model.Task{ID: awaited, Status: model.StatusDone}, nil)
	st.Storage.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *model.Task) error {
		*tk = *in
		return nil
	}).Once()
	svc := settling(t, st.Storage, todoProject(t, tk))
	svc.storage = st

	err := svc.OnHoldEvent(context.Background(), &eventmodel.Event{EventType: "task.updated", TenantID: "tenant-1", Data: []byte(`{"id":"` + awaited.Hex() + `"}`)})

	require.NoError(t, err)
	projects := []*projectmodel.Project{{ID: tk.ProjectID}}
	assert.True(t, gtd.NewIndex([]*model.Task{tk}, projects, utc.Now()).Available(tk))
}

// The claim lands after the read: the store refuses the move, and the next try sees it.
func TestSettleHold_TheClaimCameInBetween(t *testing.T) {
	tk := heldInProgress(nil)
	st := stores(t, tk)
	st.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *model.Task) error {
		tk.Claim = claimUntil(time.Hour)
		return task.ErrTaskChanged
	}).Once()
	st.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *model.Task) error {
		*tk = *in
		return nil
	}).Once()

	got, err := settling(t, st, todoProject(t, tk)).SettleHold(testCtx(), tk.ID)

	require.NoError(t, err)
	assert.Equal(t, model.StatusInProgress, got.Status)
	assert.Empty(t, got.StatusHistory)
}

func TestLiftHold_NobodyHoldsIt(t *testing.T) {
	line, review := "done by hand", model.StatusReview
	for name, c := range map[string]struct {
		claim  *model.Claim
		status *string
		lands  bool // a claim, between the read and the first write
		stands bool
		want   string
	}{
		"no claim":                  {want: model.StatusTodo},
		"a live claim":              {claim: claimUntil(time.Hour), want: model.StatusInProgress},
		"a status in the same call": {status: &review, want: model.StatusReview},
		"a claim lands meanwhile":   {lands: true, want: model.StatusInProgress},
		"a back stands":             {stands: true, want: model.StatusInProgress},
	} {
		t.Run(name, func(t *testing.T) {
			tk := heldInProgress(c.claim)
			st, projects, holds, pub := stores(t, tk), projectmocks.NewStorage(t), mocks.NewHolds(t), eventmocks.NewPublisher(t)
			lands := c.lands
			st.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *model.Task) error {
				if lands {
					assert.NotNil(t, in.PendingClaim)
					lands, tk.Claim = false, claimUntil(time.Hour)
					return task.ErrTaskChanged
				}
				*tk = *in
				return nil
			})
			projects.EXPECT().FindByID(mock.Anything, tk.ProjectID).Return(&projectmodel.Project{ID: tk.ProjectID}, nil).Maybe()
			reason := *tk.HeldBy
			holds.EXPECT().Holds(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, []*model.Task) (map[bson.ObjectID]*task.Held, error) {
				if tk.Status != model.StatusHold {
					return nil, nil // lifted and stored
				}
				return map[bson.ObjectID]*task.Held{tk.ID: {Reasons: []model.HeldReason{reason}}}, nil
			})
			pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)
			svc, _ := newTestService(t, st, projects)
			svc.publisher, svc.holds = pub, holds
			backs := mocks.NewSentBacks(t)
			backs.EXPECT().SentBack(mock.Anything, mock.Anything).Return(c.stands, nil).Maybe()
			svc.SetSentBacks(backs)

			got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{LiftHold: &line, Status: c.status})

			require.NoError(t, err)
			assert.Equal(t, c.want, got.Status)
			assert.Equal(t, c.want == model.StatusTodo, got.HeldLog[len(got.HeldLog)-1].Text == "back to todo: nobody holds it")
		})
	}
}

// A claim raises no revision, so the store is told which claim the write needs.
func TestUpdate_WhileClaimed(t *testing.T) {
	claim, title := claimUntil(time.Hour), "new"
	tk := heldInProgress(claim)
	tk.Status, tk.HeldBy = model.StatusInProgress, nil
	st := stores(t, tk)
	st.EXPECT().Update(mock.Anything, mock.MatchedBy(func(in *model.Task) bool {
		return in.PendingClaim != nil && in.PendingClaim.Held == claim
	})).Return(task.ErrTaskChanged)
	svc, _ := newTestService(t, st, todoProject(t, tk))

	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Title: &title, WhileClaimed: claim})

	assert.ErrorIs(t, err, task.ErrTaskChanged)
}
