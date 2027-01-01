package runnercli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// Another process than the runner, such as iamhero doctor, knows only the setting.
func TestAwakeChecks(t *testing.T) {
	assert.Empty(t, awakeChecks(&Config{StayAwake: true}, nil, false))
	set := awakeChecks(&Config{StayAwake: true}, nil, true)[0]
	assert.Equal(t, model.CheckOK, set.Level)
	assert.Contains(t, set.Detail, "set to stay awake")
	assert.Contains(t, set.Detail, "Whether it is held awake now is on Settings")
	assert.Contains(t, awakeChecks(&Config{}, nil, true)[0].Detail, "only during a run")
}

// The setting is read when the runner starts.
func TestAlwaysAwake_TheSettingChangedMeanwhile(t *testing.T) {
	for name, c := range map[string]struct {
		started, now  bool
		level, detail string
	}{
		"on":        {true, true, model.CheckOK, "kept awake on mains power while the runner works"},
		"off":       {false, false, model.CheckOK, "only during a run: asleep it takes no work"},
		"set later": {false, true, model.CheckWarn, "was set after this runner started"},
		"taken out": {true, false, model.CheckWarn, "was taken out after this runner started"},
	} {
		a := newAlwaysAwake(&Config{StayAwake: c.started}, func() (*Config, error) { return &Config{StayAwake: c.now}, nil })
		got := awakeChecks(&Config{}, a, true)[0]
		assert.Equal(t, c.level, got.Level, name)
		assert.Contains(t, got.Detail, c.detail, name)
	}
	off := newAlwaysAwake(&Config{StayAwake: true}, func() (*Config, error) { return &Config{}, nil })
	off.err = errors.New("caffeinate did not start")
	assert.Contains(t, off.check().Detail, "not kept awake now")
	assert.Contains(t, off.check().Fix, "restart the runner")
	a := newAlwaysAwake(&Config{StayAwake: true}, func() (*Config, error) { return nil, errors.New("no file") })
	assert.Equal(t, model.CheckOK, a.check().Level, "the file cannot be read: as it started")
}

// caffeinate does not start, then starts and ends by itself, then stays.
func TestAlwaysAwake_WarnsWhileItIsNotHeld(t *testing.T) {
	on := &Config{StayAwake: true}
	a := newAlwaysAwake(on, func() (*Config, error) { return on, nil })
	a.again = 0
	next, ended := make(chan error), make(chan error)
	a.start = func(ctx context.Context) (func() error, error) {
		select {
		case err := <-next:
			return func() error {
				select {
				case werr := <-ended:
					return werr
				case <-ctx.Done():
					return ctx.Err()
				}
			}, err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	shows := func(level, detail string) {
		t.Helper()
		old := []model.Check{{Name: "disk"}, {Name: "awake", Detail: "minutes old"}}
		require.Eventually(t, func() bool {
			c := (&Doctor{awake: a}).awakeNow(old)[1]
			return c.Level == level && strings.Contains(c.Detail, detail)
		}, 10*time.Second, time.Millisecond, detail)
		assert.Equal(t, "minutes old", old[1].Detail, "the kept checks are not changed")
	}
	go func() { next <- errors.New("no such file") }()
	release := a.hold(t.Context(), zap.NewNop())
	shows(model.CheckWarn, "not kept awake now: caffeinate did not start: no such file")
	next <- nil
	shows(model.CheckOK, "kept awake on mains power")
	ended <- errors.New("signal: killed")
	shows(model.CheckWarn, "caffeinate ended by itself: signal: killed")
	next <- nil
	shows(model.CheckOK, "")
	ended <- nil
	shows(model.CheckWarn, "caffeinate ended by itself: exit status 0")
	next <- nil
	shows(model.CheckOK, "")
	release()
	assert.Equal(t, model.CheckOK, a.check().Level, "its end with the runner is no failure")
}
