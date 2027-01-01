package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// A message that waited is not sent to a session that may not be given the task any more.
func TestHandBacks_ARetryAsksTheRightsAgain(t *testing.T) {
	r := newHand(t, "s1")
	r.out.EXPECT().Open(mock.Anything, mock.Anything, mock.Anything).Unset()
	r.out.EXPECT().Open(mock.Anything, r.set.ProjectID, []string{"s1"}).Return(nil, nil)
	r.seesAble(nil)
	h, _ := r.svc.newHanding(context.Background(), r.set, r.now, bson.NewObjectID())
	assert.ErrorIs(t, h.idle(context.Background(), "s1", bson.NewObjectID()), errSessionTaken)
}
