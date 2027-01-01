package orchestrator_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/pkg/utc"
)

// Every hand-out has an id of its own, made now whatever the age of the verdict, and all those
// of one step to one session have the same step.
func TestNewMessageID(t *testing.T) {
	step := &orchestrator.UnheldBack{Verdict: bson.NewObjectIDFromTimestamp(time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC))}
	later := &orchestrator.UnheldBack{Verdict: bson.NewObjectID()}
	first, last := step.MessageIDs("one")
	seen := map[bson.ObjectID]bool{}
	for range 1000 {
		id := step.NewMessageID("one")
		assert.False(t, seen[id])
		seen[id] = true
		assert.WithinDuration(t, utc.Now(), id.Timestamp(), time.Minute)
		assert.Equal(t, orchestrator.StepOf(first), orchestrator.StepOf(id))
	}
	assert.NotEqual(t, orchestrator.StepOf(first), orchestrator.StepOf(step.NewMessageID("ones")), "another session")
	assert.NotEqual(t, orchestrator.StepOf(first), orchestrator.StepOf(later.NewMessageID("one")), "another step")
	assert.Equal(t, orchestrator.StepOf(first), orchestrator.StepOf(last))
}
