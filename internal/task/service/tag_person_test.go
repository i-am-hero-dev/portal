package service

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// A tag entry keeps the id of a person beside the stored name, and no id of an agent.
func TestTaskService_TagKeepsWhoItWas(t *testing.T) {
	stop := errx.NotFound("tag not found on this task")
	for name, tc := range map[string]struct {
		who       actor.Actor
		label, id string
	}{
		"a person":          {actor.Actor{ID: "bob", Type: actor.TypeUser}, "you", "bob"},
		"a key of a person": {actor.Actor{ID: "tok#s1", Type: actor.TypeUser, Name: "laptop"}, "you", "bob"},
		"an agent":          {actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "work agent"}, "work agent", ""},
	} {
		t.Run(name, func(t *testing.T) {
			store := mocks.NewStorage(t)
			store.EXPECT().RemoveTag(mock.Anything, mock.Anything, mock.Anything, tc.label, tc.id).Return(stop).Once()
			s := &TaskService{storage: store}

			ctx := actor.Set(testCtx(), tc.who)
			if tc.id != "" {
				ctx = actor.WithOwner(ctx, "bob")
			}
			store.EXPECT().SetTag(mock.Anything, mock.Anything, mock.Anything, tc.label, tc.id).Return(stop).Once()
			_, err := s.RemoveTag(ctx, bson.NewObjectID().Hex(), "home")
			require.ErrorIs(t, err, stop)

			_, err = s.SetTag(ctx, bson.NewObjectID().Hex(), "home", "")

			require.ErrorIs(t, err, stop)
		})
	}
}
