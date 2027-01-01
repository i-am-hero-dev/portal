package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// A claim that ran out can still be released, much later: the log tells the two apart.
func TestRelease_TellsWhetherTheClaimHadRunOut(t *testing.T) {
	for name, left := range map[string]time.Duration{"in time": time.Hour, "ran out": -time.Hour} {
		t.Run(name, func(t *testing.T) {
			id := bson.NewObjectID()
			store := mocks.NewStorage(t)
			store.EXPECT().FindByID(mock.Anything, id).Return(&model.Task{ID: id, Claim: &model.Claim{ActorID: "tok#one", ExpiresAt: utc.Now().Add(left)}}, nil)
			store.EXPECT().ClearClaim(mock.Anything, id, "tok#one", mock.Anything, false).Return(nil)
			var got model.ClaimEvent
			store.EXPECT().AppendClaimEvent(mock.Anything, id, mock.MatchedBy(func(ev model.ClaimEvent) bool { got = ev; return true })).Return(nil).Once()
			svc, _ := newTestService(t, store, &mockProjectStorage{})
			_, err := svc.Release(actor.Set(testCtx(), actor.Actor{ID: "tok#one", Type: actor.TypeAgent}), id.Hex())
			require.NoError(t, err)
			assert.Equal(t, left < 0, got.Lapsed)
			assert.Equal(t, "tok#one", got.HolderID)
		})
	}
}
