package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

func TestCanLaunchAgain(t *testing.T) {
	setup := notFilled(errors.New("disk is full"))
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"setup":                      {setup, true},
		"setup, marked twice":        {notFilled(fmt.Errorf("again: %w", setup)), true},
		"the agent was not ready":    {errNotAttached, true},
		"it may have its message":    {errors.New("persist first command"), false},
		"its agent may be there":     {errors.Join(setup, errNotRolledBack), false},
		"stopped":                    {notFilled(errStoppedEarly), false},
		"the hub ended the run":      {notFilled(ErrRunGone), false},
		"another runner has the run": {notFilled(ErrStaleEpoch), false},
		"no review":                  {notFilled(fmt.Errorf("review: %w", hopeless{errors.New("no model")})), false},
		"no commit":                  {notFilled(errBadCommit), false},
		"two commits":                {notFilled(errAmbiguousCommit), false},
	} {
		assert.Equal(t, c.want, canLaunchAgain(c.err), name)
	}
	require.NoError(t, notFilled(nil))
}

// An agent that may still be there keeps its folders, and nothing is launched beside it.
func TestLaunchTwice_LeavesAnAgentThatMayBeThere(t *testing.T) {
	l := &Loop{Hub: (&fakeHub{}).mock(t), Cfg: &Config{DataDir: t.TempDir()}, Log: zap.NewNop(), Beat: time.Minute, again: time.Millisecond}
	info := filepath.Join(keeperBase(l.Cfg.DataDir, runA), "1", "keeper.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(info), 0o700))
	require.NoError(t, os.WriteFile(info, []byte("{"), 0o600)) // its state cannot be read
	tries := 0
	err := l.launchTwice(t.Context(), &proto.Run{ID: runA, ReviewCommit: "abcdef1"}, func(context.Context, *proto.Run) error {
		tries++
		return notFilled(os.ErrPermission)
	})
	require.ErrorIs(t, err, os.ErrPermission)
	require.ErrorIs(t, err, errNotRolledBack, "the hub hears that it may still be there")
	require.Equal(t, 1, tries)
	require.FileExists(t, info)
}
