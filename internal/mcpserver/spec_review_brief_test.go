package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Who takes the task reads the newest review of its text in the brief.
func TestBriefOf_TheSpecReview(t *testing.T) {
	older := &taskmodel.Comment{ID: bson.NewObjectID(), Body: "## Spec review: back"}
	newest := &taskmodel.Comment{ID: bson.NewObjectID(), Body: "## Spec review: ready"}
	b := briefOf([]*taskmodel.Comment{older, newest}, &taskmodel.Task{})
	require.NotNil(t, b.SpecReview)
	assert.Equal(t, newest.ID.Hex(), b.SpecReview.ID)
}
