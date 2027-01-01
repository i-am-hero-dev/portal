package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A relaunched Claude review reads the task data that the hub sent with the relaunch;
// the hub's rules above it stay as the first launch wrote them.
func TestFreshReviewFile_TheTaskAsTheHubHasItNow(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	r := &proto.Run{TaskKey: "DEMO-1", Title: "prices", TaskData: "old text", ReviewModel: "claude-sonnet-5-6", ReviewCommit: "1234567", ReviewTasks: []string{"DEMO-1"}, Repos: []string{"acme/shop"}}
	first := codexPrompt(r)
	path := filepath.Join(work, model.ReviewPromptFile)
	require.NoError(t, os.WriteFile(path, []byte(first), 0o600))

	r.TaskData = "new text"
	require.NoError(t, freshReviewFile(work, r))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, codexPrompt(r), string(got))
	assert.NotContains(t, string(got), "old text")

	other := t.TempDir() // a run that is no review of a commit, or that has no file
	require.NoError(t, freshReviewFile(other, &proto.Run{TaskData: "x"}))
	require.NoError(t, freshReviewFile(other, r))
	_, err = os.Stat(filepath.Join(other, model.ReviewPromptFile))
	assert.ErrorIs(t, err, os.ErrNotExist, "nothing is written where there was nothing")
}
