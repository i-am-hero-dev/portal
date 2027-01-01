package dockertool

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ory/dockertest/v3/docker"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// volumeGone waits until Docker has removed the volume: it does so a moment after the
// container is gone. Any other answer than "no such volume" is an error at once, and so is
// the end of the wait, also when Docker is still being asked or answers too late.
func volumeGone(ctx context.Context, inspect func(name string) (*docker.Volume, error), name string, wait, every time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	end, _ := ctx.Deadline()
	over := func() bool { return ctx.Err() != nil || !utc.Now().Before(end) } // Done may come after the end
	late := fmt.Errorf("the volume %s is still there after %s, or Docker did not answer", name, wait)
	for !over() {
		looked := make(chan error, 1) // a look that nobody waits for any more ends too
		go func() {
			_, err := inspect(name)
			looked <- err
		}()
		var err error
		select {
		case <-ctx.Done():
			return late
		case err = <-looked:
		}
		switch {
		case over():
			return late
		case errors.Is(err, docker.ErrNoSuchVolume):
			return nil
		case err != nil:
			return fmt.Errorf("look at the volume %s: %w", name, err)
		}
		select {
		case <-ctx.Done():
			return late
		case <-time.After(every):
		}
	}
	return late
}

// slowContext has its deadline, and nobody is told when it has passed: what a busy machine
// does for a moment.
type slowContext struct {
	context.Context
	end time.Time
}

func (c slowContext) Deadline() (time.Time, bool) { return c.end, true }

// The clock decides, not whether the end was already announced.
func TestVolumeGone_TheEndIsAnnouncedLate(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ answer, every time.Duration }{
		"the answer comes after the end":         {answer: 60 * time.Millisecond, every: time.Millisecond},
		"the next look would be after the end":   {every: 60 * time.Millisecond},
		"the next look would be just at the end": {every: 50 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				begin, looks := utc.Now(), 0
				err := volumeGone(slowContext{t.Context(), begin.Add(50 * time.Millisecond)}, func(string) (*docker.Volume, error) {
					looks++
					time.Sleep(c.answer)
					if time.Since(begin) < 50*time.Millisecond {
						return &docker.Volume{}, nil
					}
					return nil, docker.ErrNoSuchVolume
				}, "v1", time.Minute, c.every)
				require.ErrorContains(t, err, "the volume v1 is still there")
				require.Equal(t, 1, looks)
			})
		})
	}
}

// The time in these cases is that of synctest, so none depends on how busy the machine is.
func TestVolumeGone(t *testing.T) {
	t.Parallel()
	gone := fmt.Errorf("docker: %w", docker.ErrNoSuchVolume)
	away := errors.New("Docker is away")
	for name, c := range map[string]struct {
		removed time.Duration // when the volume goes, counted from the start
		then    error         // what Docker answers from then on
		answer  time.Duration // how long it takes to answer
		every   time.Duration
		looks   int32
		says    string // the error, empty for none
	}{
		"a moment after the container":         {removed: 15 * time.Millisecond, then: gone, every: 10 * time.Millisecond, looks: 3},
		"never":                                {removed: time.Hour, every: 9 * time.Millisecond, looks: 12, says: "the volume v1 is still there after 100ms"},
		"another error":                        {then: away, every: 10 * time.Millisecond, looks: 1, says: away.Error()},
		"gone after the end, between looks":    {removed: 150 * time.Millisecond, then: gone, every: 200 * time.Millisecond, looks: 1, says: "is still there after 100ms"},
		"the answer comes after the end":       {then: gone, answer: 150 * time.Millisecond, every: 10 * time.Millisecond, looks: 1, says: "is still there after 100ms"},
		"the answer comes just before the end": {then: gone, answer: 90 * time.Millisecond, every: 10 * time.Millisecond, looks: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var looks atomic.Int32
				begin := utc.Now()
				err := volumeGone(t.Context(), func(string) (*docker.Volume, error) {
					looks.Add(1)
					time.Sleep(c.answer)
					if time.Since(begin) < c.removed {
						return &docker.Volume{}, nil
					}
					return nil, c.then
				}, "v1", 100*time.Millisecond, c.every)
				require.LessOrEqual(t, time.Since(begin), 100*time.Millisecond)
				time.Sleep(c.answer) // for the look that nobody waited for
				require.Equal(t, c.looks, looks.Load())
				if c.says == "" {
					require.NoError(t, err)
					return
				}
				require.ErrorContains(t, err, c.says)
			})
		})
	}
}
