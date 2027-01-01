package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// A text that the task had, one that did not fit and one of a closed task leave no entry.
func TestAddedByReviews(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	entry := func(action string, review bool, age time.Duration) ScenarioChange {
		return ScenarioChange{Action: action, Review: review, At: now.Add(-age)}
	}
	task := &Task{ScenarioHistory: []ScenarioChange{
		entry(ScenarioAdded, true, time.Hour),
		entry(ScenarioAdded, true, 24*time.Hour),
		entry(ScenarioAdded, false, time.Hour),
		entry(ScenarioEdited, true, time.Hour),
	}}
	assert.Equal(t, 1, task.AddedByReviews(now))
	assert.Zero(t, (&Task{}).AddedByReviews(now))
}
