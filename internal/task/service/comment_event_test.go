package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// The parent's Subtasks list shows what a reviewed subtask waits for: only a
// review or a report of the subtask names the parent.
func TestCommentEvent_NamesTheParent(t *testing.T) {
	parent := bson.NewObjectID()
	sub := &model.Task{ID: bson.NewObjectID(), ParentTaskID: &parent}
	for kind, want := range map[string]string{
		model.CommentReview: parent.Hex(), model.CommentReport: parent.Hex(), model.CommentNote: "", model.CommentProgress: "",
	} {
		c := &model.Comment{TaskID: sub.ID, Type: kind}
		assert.Equal(t, want, commentEvent(c, sub)["parentTaskID"], kind)
		assert.Empty(t, commentEvent(c, nil)["parentTaskID"])
		assert.Empty(t, commentEvent(c, &model.Task{})["parentTaskID"])
	}
}
