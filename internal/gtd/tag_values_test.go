package gtd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestTagValues_CountsOpenTasksPerValue(t *testing.T) {
	task := func(status string, tags ...taskmodel.TagPair) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Status: status, Tags: tags}
	}
	sasha, ivan := taskmodel.TagPair{Key: "person", Value: "sasha"}, taskmodel.TagPair{Key: "person", Value: "ivan"}
	idx := NewIndex([]*taskmodel.Task{
		task(taskmodel.StatusTodo, sasha, ivan),
		task(taskmodel.StatusTodo, taskmodel.TagPair{Key: "person", Value: "Sasha"}),
		task(taskmodel.StatusDone, ivan),
		task(taskmodel.StatusTodo, taskmodel.TagPair{Key: "home"}),
	}, nil, utc.Now())
	got := idx.TagValues()
	assert.Len(t, got, 1, "bare tags have no values")
	vs := got["person"]
	if assert.Len(t, vs, 2) {
		assert.Equal(t, "Sasha", vs[0].Value, "one spelling, chosen deterministically")
		assert.Equal(t, 2, vs[0].Open, "case-insensitive")
		assert.Equal(t, "ivan", vs[1].Value)
		assert.Equal(t, 1, vs[1].Open, "done task not counted")
		assert.Equal(t, "person:Sasha", vs[0].Ref())
	}
}
