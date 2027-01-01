package gtd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// A due time or a defer end ahead of now is the next boundary, ahead of the
// midnight; with none, the next UTC midnight is.
func TestNextBoundary(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	midnight := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)

	none := NewIndex(nil, nil, now)
	assert.Equal(t, midnight, none.NextBoundary())
	assert.Equal(t, midnight.AddDate(0, 0, -1), none.LastBoundary())

	due := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	defer1 := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)
	later := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	idx := NewIndex([]*taskmodel.Task{
		{ID: bson.NewObjectID(), Status: "todo", DueAt: &due},
		{ID: bson.NewObjectID(), Status: "todo", DeferUntil: &defer1},
		{ID: bson.NewObjectID(), Status: "todo", DueAt: &later},
	}, nil, now)
	assert.Equal(t, defer1, idx.NextBoundary())

	idx = NewIndex([]*taskmodel.Task{{ID: bson.NewObjectID(), Status: "todo", DueAt: &due}}, nil, now)
	assert.Equal(t, due.Add(time.Second), idx.NextBoundary(), "overdue turns on just after the due time")
}

// The last date that came counts, not one ahead nor one of a closed task.
func TestLastBoundary(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	at := func(hour, minute int) *time.Time {
		v := time.Date(2026, 12, 18, hour, minute, 0, 0, time.UTC)
		return &v
	}
	idx := NewIndex([]*taskmodel.Task{
		{ID: bson.NewObjectID(), Status: "todo", DeferUntil: at(8, 0)},
		{ID: bson.NewObjectID(), Status: "todo", DueAt: at(9, 0)},
		{ID: bson.NewObjectID(), Status: "todo", DueAt: at(11, 0)},
		{ID: bson.NewObjectID(), Status: "done", DueAt: at(9, 30)},
	}, nil, now)
	assert.Equal(t, at(9, 0).Add(time.Second), idx.LastBoundary())
	assert.Equal(t, now, NewIndex([]*taskmodel.Task{{ID: bson.NewObjectID(), Status: "todo", DeferUntil: &now}}, nil, now).LastBoundary(), "a defer that ends now has come")
}
