package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestReviewedSHA(t *testing.T) {
	id := bson.NewObjectID()
	held := &taskmodel.Task{ReviewHold: &taskmodel.ReviewHold{ID: id, SHA: "aaaaaaaa"}}
	asked := &reaction.Request{Record: &reaction.Record{SHA: "bbbbbbbb"}}
	assert.Equal(t, "aaaaaaaa", reviewedSHA(held, nil, " "+id.Hex()))
	assert.Equal(t, "bbbbbbbb", reviewedSHA(held, asked, id.Hex()), "a review that was asked for")
	assert.Empty(t, reviewedSHA(held, nil, bson.NewObjectID().Hex()), "a review that was replaced")
	assert.Empty(t, reviewedSHA(&taskmodel.Task{}, nil, ""))
}
