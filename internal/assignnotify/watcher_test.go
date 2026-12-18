package assignnotify

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
)

type recorder struct {
	got []Notice
	err error
}

func (r *recorder) Start(_ context.Context, n Notice) error {
	r.got = append(r.got, n)
	return r.err
}

// Without a sender the watcher does nothing; with one it starts exactly the
// notices Decide allows, and a failing start is logged, not raised.
func TestWatcher(t *testing.T) {
	w := NewWatcher(zap.NewNop())
	c := task.Change{Kind: task.ChangeAssignee, To: "alice", Task: assigned("alice")}
	w.TaskChanged(asPerson("bob"), c) // no sender yet: must not panic

	r := &recorder{}
	w.Use(r)
	w.TaskChanged(asPerson("bob"), c)
	w.TaskChanged(asPerson("alice"), c) // own action
	require.Len(t, r.got, 1)
	assert.Equal(t, KindAssigned, r.got[0].Kind)

	r.err = errors.New("temporal down")
	w.TaskChanged(asPerson("bob"), c) // logged only
	assert.Len(t, r.got, 2)
}
