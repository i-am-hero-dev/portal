package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
)

// Which waiting claim is left is what Stuck reads, tested in storage.
func TestLine_Parked(t *testing.T) {
	held := "DEMO-31 is held by a claim that only waits, and iamhero could not release it: "
	got := line(&model.Event{Kind: model.EventParked, TaskKey: "DEMO-31", SessionID: "s1"})
	assert.Equal(t, held+"session s1, its holder, works on another task. Ask that session to release it", got)
	got = line(&model.Event{Kind: model.EventParked, TaskKey: "DEMO-31"})
	assert.Contains(t, got, held+"nobody can tell which session holds it")
}

func TestLine_Readable(t *testing.T) {
	got := line(&model.Event{Kind: model.EventReadable, TaskKey: "DEMO-9"})
	assert.Equal(t, "DEMO-9 waits for a review of its text, and a reader is there now: start it", got)
}
