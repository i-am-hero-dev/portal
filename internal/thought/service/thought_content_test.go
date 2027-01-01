package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/thought"
	"iamhero.dev/internal/thought/model"
)

// HERO-133: an inbox item's text can be corrected before it is processed.
func TestUpdateContent(t *testing.T) {
	ctx := ctxWithTenant()
	svc, storage, pub := newTestService(t)
	id := bson.NewObjectID()
	raw := &model.Thought{ID: id, Content: "паркан", Status: model.StatusRaw}

	_, err := svc.UpdateContent(ctx, id.Hex(), "   ")
	require.ErrorIs(t, err, thought.ErrContentRequired)

	storage.EXPECT().FindByID(ctx, id).Return(raw, nil).Once()
	storage.EXPECT().Update(ctx, mock.AnythingOfType("*model.Thought")).Return(nil).Once()
	pub.EXPECT().Publish(ctx, mock.Anything).Return(nil).Maybe()
	got, err := svc.UpdateContent(ctx, id.Hex(), "  паркан\nзелена фарба ")
	require.NoError(t, err)
	assert.Equal(t, "паркан\nзелена фарба", got.Content)

	done := &model.Thought{ID: id, Content: "x", Status: model.StatusCrystallized}
	storage.EXPECT().FindByID(ctx, id).Return(done, nil).Once()
	_, err = svc.UpdateContent(ctx, id.Hex(), "y")
	require.ErrorIs(t, err, thought.ErrAlreadyCrystallized)
}
