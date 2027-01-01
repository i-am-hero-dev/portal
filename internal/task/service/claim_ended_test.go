package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// endedStore holds the claims of an ended session. What fails stays held.
type endedStore struct {
	*mockStorage
	held  []*taskmodel.Task
	fails map[bson.ObjectID]error
	freed []bson.ObjectID
	log   []taskmodel.ClaimEvent
}

func (s *endedStore) AppendClaimEvent(_ context.Context, _ bson.ObjectID, ev taskmodel.ClaimEvent) error {
	s.log = append(s.log, ev)
	return nil
}

func (s *endedStore) ClaimsOfEnded(context.Context, *taskmodel.EndedHolder, time.Time) ([]*taskmodel.Task, error) {
	var out []*taskmodel.Task
	for _, t := range s.held {
		if !contains(s.freed, t.ID) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (s *endedStore) ClearClaimOfEnded(_ context.Context, id bson.ObjectID, _ *taskmodel.Claim, _ *taskmodel.EndedHolder, _ time.Time) error {
	if err := s.fails[id]; err != nil {
		return err
	}
	s.freed = append(s.freed, id)
	return nil
}

func contains(ids []bson.ObjectID, id bson.ObjectID) bool {
	for _, i := range ids {
		if i == id {
			return true
		}
	}
	return false
}

func TestReleaseEnded_OneFailureKeepsNoOther(t *testing.T) {
	a, b, c := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	claim := &taskmodel.Claim{ActorID: "tok#7-100-5", ActorType: "agent"}
	st := &endedStore{
		mockStorage: &mockStorage{findByIDFn: func(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, Status: taskmodel.StatusInProgress}, nil
		}},
		held:  []*taskmodel.Task{{ID: a, Claim: claim}, {ID: b, Claim: claim}, {ID: c, Claim: claim}},
		fails: map[bson.ObjectID]error{a: errors.New("no database"), b: task.ErrClaimNotHeld},
	}
	svc, pub := newTestService(t, st, &mockProjectStorage{})
	ctx := tenant.Set(context.Background(), "t1")
	require.ErrorContains(t, svc.ReleaseEnded(ctx, &taskmodel.EndedHolder{}), "no database")
	require.Equal(t, []bson.ObjectID{c}, st.freed)
	require.Len(t, pub.published, 1, "only what was freed is told")
	require.Equal(t, "task.released", pub.published[0].EventType, "this wakes the orchestrator")
	require.Len(t, st.log, 1)
	require.Equal(t, taskmodel.ClaimActionReleased, st.log[0].Action)
	require.Equal(t, claim.ActorID, st.log[0].ByID, "the holder gave it back")

	st.fails = nil
	require.NoError(t, svc.ReleaseEnded(ctx, &taskmodel.EndedHolder{}), "told again, the rest goes")
	require.Equal(t, []bson.ObjectID{c, a, b}, st.freed)
}
