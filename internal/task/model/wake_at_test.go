package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Only an open check task with a date is announced.
func TestWakeAt(t *testing.T) {
	at := time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)
	links := []Link{{Kind: LinkPR, URL: "https://example.com/1"}, {Kind: LinkChecks, URL: "DEMO-1", Key: ChecksKey(bson.NewObjectID())}}
	for name, c := range map[string]struct {
		task Task
		want bool
	}{
		"check":     {Task{Status: StatusTodo, DeferUntil: &at, Links: links}, true},
		"no date":   {Task{Status: StatusTodo, Links: links}, false},
		"no check":  {Task{Status: StatusTodo, DeferUntil: &at, Links: links[:1]}, false},
		"done":      {Task{Status: StatusDone, DeferUntil: &at, Links: links}, false},
		"cancelled": {Task{Status: StatusCancelled, DeferUntil: &at, Links: links}, false},
		"parked":    {Task{Status: StatusSomeday, DeferUntil: &at, Links: links}, false},
		"deleted":   {Task{Status: StatusTodo, DeferUntil: &at, Links: links, DeletedAt: &at}, false},
	} {
		assert.Equal(t, c.want, c.task.WakeAt() != nil, name)
	}
}
