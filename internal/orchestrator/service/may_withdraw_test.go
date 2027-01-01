package service_test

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
	"iamhero.dev/internal/orchestrator/service"
	servicemocks "iamhero.dev/internal/orchestrator/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// asked is the service over mocks of what knows the sessions of one project,
// where the session "one" is open and gets its tasks.
func asked(t *testing.T, project bson.ObjectID, events *mocks.Events) *service.Service {
	t.Helper()
	store, sessions := mocks.NewStore(t), servicemocks.NewSessions(t)
	store.EXPECT().Get(t.Context(), project).Return(&model.Settings{ProjectID: project, Sessions: []string{"one"}}, nil).Maybe()
	sessions.EXPECT().OpenSessions(t.Context(), project).Return([]orchestrator.Session{{ID: "one"}, {ID: "two"}}, nil).Maybe()
	svc, err := service.New(&service.Config{Store: store, Facts: mocks.NewRunFacts(t), Events: events, Tasks: servicemocks.NewTasks(t), Sessions: sessions, Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc
}

// recent matches the time of a question asked now.
func recent() any {
	return mock.MatchedBy(func(at time.Time) bool { return utc.Now().Sub(at).Abs() < time.Minute })
}

// A task stays with the session that has seen it, and with the author of a
// commit that came back while that session is free.
func TestMayWithdraw(t *testing.T) {
	for name, tc := range map[string]struct {
		seen bool
		back *model.Back
		want error
	}{
		"it has seen the task":        {seen: true, want: orchestrator.ErrSeen},
		"it has not, and wrote none":  {},
		"it is the author and free":   {back: &model.Back{SessionID: "one", State: model.AuthorFree}, want: orchestrator.ErrAuthorWaits},
		"the author is another one":   {back: &model.Back{SessionID: "two", State: model.AuthorFree}},
		"the author has turned it in": {back: &model.Back{SessionID: "one", State: model.AuthorFree, Declined: true}},
	} {
		t.Run(name, func(t *testing.T) {
			project, now := bson.NewObjectID(), utc.Now()
			k := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: project, Key: "DEMO-1", Assignment: &taskmodel.Assignment{
				ID: bson.NewObjectID(), SessionID: "one", AssignedAt: now, ExpiresAt: now.Add(time.Hour),
			}}
			events := mocks.NewEvents(t)
			events.EXPECT().Seen(t.Context(), k.Assignment, []string{"one"}, recent()).Return(tc.seen, nil)
			if !tc.seen {
				backs := map[bson.ObjectID]*model.Back{}
				if tc.back != nil {
					backs[k.ID] = tc.back
				} else {
					events.EXPECT().SentBack(t.Context(), k).Return(false, nil)
				}
				events.EXPECT().Backs(t.Context(), []bson.ObjectID{k.ID}, []string{"one"}, recent()).Return(backs, nil)
			}
			err := asked(t, project, events).MayWithdraw(t.Context(), k)
			if tc.want == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, tc.want)
		})
	}
}

// Free are those that are open in the project and could take a task.
func TestFreeSessions_OpenAndWithoutWork(t *testing.T) {
	project := bson.NewObjectID()
	events := mocks.NewEvents(t)
	events.EXPECT().Free(t.Context(), []string{"one", "gone"}, recent()).Return([]string{"one", "gone"}, nil)
	free, err := asked(t, project, events).FreeSessions(t.Context(), project, []string{"one", "gone"})
	require.NoError(t, err)
	assert.Equal(t, []orchestrator.Session{{ID: "one"}}, free)
}
