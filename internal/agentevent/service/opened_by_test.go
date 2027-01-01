package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/sessionrelay"
)

// A session without a terminal was started by a script or a runner: nobody could
// hand it a task, so it is not told of as a new one. Codex reports only open ones.
func TestByPerson(t *testing.T) {
	assert.True(t, byPerson(&model.Hook{SessionID: "new", Process: &model.Process{TTY: "ttys001"}}))
	assert.False(t, byPerson(&model.Hook{SessionID: "script", Process: &model.Process{}}))
	assert.False(t, byPerson(&model.Hook{SessionID: "script"}))
	assert.True(t, byPerson(&model.Hook{SessionID: sessionrelay.CodexPrefix + "one"}))
}
