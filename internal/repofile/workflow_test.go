package repofile_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/pkg/temporaltest"
)

func workflowEnv(a *repofile.Activity) *testsuite.TestWorkflowEnvironment {
	env := temporaltest.NewEnv()
	env.RegisterWorkflow(repofile.Workflow)
	env.RegisterActivityWithOptions(a.Sync, activity.RegisterOptions{Name: repofile.SyncActivity})
	env.RegisterActivityWithOptions(a.GiveUp, activity.RegisterOptions{Name: repofile.GiveUpActivity})
	return env
}

func TestWorkflow_GivesUpOnce(t *testing.T) {
	w := newWorld(t, link("a.md"))
	w.found()
	w.gh.EXPECT().ReadAt(mock.Anything, mock.Anything, mock.Anything, mock.Anything, "a.md").
		Return(nil, errors.New("502")).Times(10) // the tries end
	w.files.EXPECT().Keep(mock.Anything, w.tk.ID, mock.Anything).Return(nil)
	w.files.EXPECT().List(mock.Anything, w.tk.ID).Return(nil, nil)
	files, save := w.saved()
	save.Once()
	env := workflowEnv(w.a)
	env.ExecuteWorkflow(repofile.Workflow, w.in)
	require.NoError(t, env.GetWorkflowError())
	assert.False(t, files["a.md"].Ready())
}

// A link that is added while another one fails gets its own tries at once.
func TestWorkflow_LinkAddedDuringTheTries(t *testing.T) {
	w := newWorld(t, link("bad.md"))
	w.found()
	down := true
	w.gh.EXPECT().ReadAt(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ *ghinstall.Use, _, at, path string) (*repofile.Read, error) {
			switch {
			case down:
				return nil, errors.New("502")
			case path == "new.md":
				return &repofile.Read{SHA: at, Blob: "b", Data: []byte("# hi")}, nil
			}
			return nil, repofile.Refuse("no such file")
		})
	w.files.EXPECT().Keep(mock.Anything, w.tk.ID, mock.Anything).Return(nil)
	w.files.EXPECT().List(mock.Anything, w.tk.ID).Return(nil, nil)
	files, save := w.saved()
	save.Times(2)
	env := workflowEnv(w.a)
	env.RegisterDelayedCallback(func() {
		w.tk.Links, down = append(w.tk.Links, link("new.md")), false
		env.SignalWorkflow(repofile.AgainSignal, nil)
	}, time.Minute)
	env.ExecuteWorkflow(repofile.Workflow, w.in)
	require.NoError(t, env.GetWorkflowError())
	assert.True(t, files["new.md"].Ready())
	assert.Equal(t, "no such file", files["bad.md"].Problem, "it was asked again, not given up")
}

func TestGiveUp_OnlyTheLinksThatWereTried(t *testing.T) {
	w := newWorld(t, link("bad.md"), link("new.md"))
	w.found()
	w.keeps(2)
	w.nothingStored(1)
	files, save := w.saved()
	save.Once()
	w.in.Links = []string{key("bad.md")}
	require.NoError(t, w.a.GiveUp(context.Background(), w.in))
	assert.Contains(t, files, "bad.md")
	assert.NotContains(t, files, "new.md")
}
