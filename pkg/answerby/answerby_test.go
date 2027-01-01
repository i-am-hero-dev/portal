package answerby_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/answerby"
)

func TestPastRequest(t *testing.T) {
	ordinary, cancel := context.WithTimeout(t.Context(), time.Hour)
	waited := answerby.With(ordinary)
	cancel()

	_, has := answerby.PastRequest(ordinary).Deadline()
	assert.False(t, has)
	assert.NoError(t, answerby.PastRequest(ordinary).Err(), "the end of the request stops nothing")
	_, has = answerby.PastRequest(waited).Deadline()
	assert.True(t, has)
	assert.Error(t, answerby.PastRequest(waited).Err())
}
