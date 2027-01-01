//go:build night

package runnercli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

const scheduledText = "Scheduled by iamhero: count the rows"

// inFolder makes the session one that a scheduled message started in dir.
func inFolder(dir string) func(*sendEnv) {
	return func(e *sendEnv) {
		e.start = &proto.Start{Folder: dir, Prompt: scheduledText}
		require.NoError(e.t, e.runs.Set(e.t.Context(), e.rn.TenantID, e.run.ID, bson.D{
			{Key: "start", Value: model.RunStart{Folder: dir, Prompt: scheduledText, On: "server"}}, {Key: "pipeline", Value: model.SessionPipeline},
		}))
	}
}

func savedProject(t *testing.T) (dir, file string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	file = filepath.Join(dir, "rows.csv")
	require.NoError(t, os.WriteFile(file, []byte("a,b"), 0o600))
	return dir, file
}

// The session works in the saved folder, hears the message first and not the
// task's title, and its clean-up leaves the folder alone.
func TestStartInFolder_MessageFirstAndTheFolderStays(t *testing.T) {
	t.Parallel()
	dir, file := savedProject(t)
	where := strings.Replace(listeningAgent, `echo "START`, `echo "AT $(pwd -P)" >> "$AGENT_LOG"; echo "START`, 1)
	e := startSendEnv(t, where, true, inFolder(dir))
	require.Contains(t, e.log(), "AT "+dir+"\n")
	require.Zero(t, e.messages("hello"), "the title is not sent")
	require.Equal(t, dir, e.fresh().Folder, "the run shows where it is")
	e.finishes()
	require.FileExists(t, file)
	require.False(t, e.fresh().Hosted.Kept)
	require.False(t, e.fresh().CanHandOff())
}

func TestStartInFolder_RetryKeepsMessageAndFolder(t *testing.T) {
	t.Parallel()
	dir, file := savedProject(t)
	e := startSendEnv(t, silentAgent, false, inFolder(dir))
	e.stop()
	e.kill()
	e.open()
	eventually(t, func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second, 50*time.Millisecond)
	press := e.web("")
	require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
	e.executed(press.ID)
	require.Equal(t, 1, e.messages("The task was: "+scheduledText))
	e.finishes()
	require.FileExists(t, file)
}
