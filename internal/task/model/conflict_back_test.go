package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTask_ConflictBack(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	conflict := StatusChange{From: StatusReview, To: StatusInProgress, ConflictBack: true, ChangedAt: at}
	handed := StatusChange{From: StatusInProgress, To: StatusReview, ChangedAt: at.Add(time.Hour)}
	for name, c := range map[string]struct {
		task  Task
		stand bool
	}{
		"moved for a conflict": {Task{Status: StatusInProgress, StatusHistory: []StatusChange{conflict}}, true},
		"held since":           {Task{Status: StatusHold, HeldFrom: StatusInProgress, StatusHistory: []StatusChange{conflict}}, true},
		"handed over again":    {Task{Status: StatusReview, StatusHistory: []StatusChange{conflict, handed}}, false},
		"moved by hand later":  {Task{Status: StatusInProgress, StatusHistory: []StatusChange{conflict, handed, {To: StatusInProgress}}}, false},
		"no conflict":          {Task{Status: StatusInProgress, StatusHistory: []StatusChange{{To: StatusInProgress}}}, false},
	} {
		got, ok := c.task.ConflictBack()
		assert.Equal(t, c.stand, ok, name)
		if c.stand {
			assert.Equal(t, at, got, name)
		}
	}
}
