package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

func TestNotTakenOver(t *testing.T) {
	claimed := errx.Conflict("this task is claimed (bot)")
	assert.Equal(t, "not taken over: this task is claimed (bot)", notTakenOver(claimed, ""))
	assert.Equal(t, "not taken over: this task is claimed (bot)", notTakenOver(fmt.Errorf("queue: %w", claimed), ""))
	assert.Equal(t, "not taken over: herdr is closed", notTakenOver(errx.Conflict(model.NotTakenOver+"herdr is closed"), ""), "said once")
	assert.Equal(t, "not taken over: herdr is closed · the run before: exit 1", notTakenOver(errx.Conflict("herdr is closed"), "exit 1"))
	for _, err := range []error{errors.New("mongo: 10.0.0.1 is down"), errx.Internal("mongo: 10.0.0.1 is down")} {
		got := notTakenOver(err, "")
		assert.Contains(t, got, "something went wrong")
		assert.NotContains(t, got, "mongo", "details stay in the log")
	}
}
