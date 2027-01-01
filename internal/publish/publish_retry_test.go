package publish

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublish_ToldOnceWhenTheAnswerWasLost(t *testing.T) {
	for name, out := range map[string]bool{"published": true, "not confirmed": false} {
		w := accepted()
		w.out, w.lostAnswers = out, 1
		w.publish(t)
		assert.Zero(t, w.lostAnswers, name)
		assert.Len(t, w.comments, 1, name)
	}
}

func TestPublish_ToldAfterAFailedWrite(t *testing.T) {
	w := accepted()
	tries := 0
	w.failTell = func() error {
		if tries++; tries < 3 {
			return errors.New("MongoDB is away")
		}
		return nil
	}
	w.publish(t)
	assert.Equal(t, 3, tries)
	assert.Len(t, w.comments, 1)
}

func TestPublish_EachYesIsTold(t *testing.T) {
	w := accepted()
	w.run.OK = false
	w.publish(t)
	w.run.OK = true
	w.publish(t)
	require.Len(t, w.comments, 2)
	assert.Contains(t, w.comments[0], "**Not published")
	assert.Contains(t, w.comments[1], "**Published")
}
