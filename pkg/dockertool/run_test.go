package dockertool

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRetryPort_OnlyATakenPortIsTriedAgain(t *testing.T) {
	taken, other := errors.New("listen tcp4 0.0.0.0:34616: bind: address already in use"), errors.New("no such image")
	allocated := errors.New("Bind for 0.0.0.0:57628 failed: port is already allocated")
	for name, c := range map[string]struct {
		answers []error
		want    error
	}{
		"free at once":   {[]error{nil}, nil},
		"taken once":     {[]error{taken, nil}, nil},
		"by a container": {[]error{allocated, nil}, nil},
		"by both":        {[]error{allocated, taken, nil}, nil},
		"always taken":   {[]error{taken, taken, taken}, taken},
		"another error":  {[]error{other}, other},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			err := retryPort(func(again bool) error {
				assert.Equal(t, calls > 0, again)
				calls++
				return c.answers[calls-1]
			})
			assert.Equal(t, c.want, err)
			assert.Equal(t, len(c.answers), calls)
		})
	}
}
