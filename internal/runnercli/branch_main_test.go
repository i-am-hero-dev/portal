package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// writes commits file with text and returns the commit.
func (e *copyEnv) writes(dir, file, text string) string {
	e.t.Helper()
	require.NoError(e.t, os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o700))
	require.NoError(e.t, os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600))
	run(e.t, dir, "add", "-A")
	run(e.t, dir, "-c", "user.email=o@example.com", "-c", "user.name=o", "commit", "-q", "-m", "write "+file)
	return run(e.t, dir, "rev-parse", "HEAD")
}

// mainMoves commits to main on GitHub.
func (e *copyEnv) mainMoves(file, text string) string {
	e.t.Helper()
	run(e.t, e.other, "fetch", "-q", "origin")
	run(e.t, e.other, "checkout", "-q", "-B", "main", "origin/main")
	sha := e.writes(e.other, file, text)
	run(e.t, e.other, "push", "-q", "origin", "main")
	return sha
}

// round runs a session that writes a file and ends well.
func (e *copyEnv) round(file, text string) string {
	e.t.Helper()
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	sha := e.writes(folder, file, text)
	e.ends(r, id, true)
	require.Equal(e.t, sha, e.onGitHub("hero/DEMO-1"))
	return sha
}

func (e *copyEnv) note(folder string) string {
	return e.loop.workspace().behindNote(e.t.Context(), []string{folder})
}

func TestStartsRound(t *testing.T) {
	for want, runs := range map[bool][]proto.Run{
		true:  {{Mode: model.ModeAuto}, {Mode: model.ModeHandsOn}, {Mode: model.ModeTest}},
		false: {{Mode: model.ModeHandsOn, TakeOver: true}, {Mode: model.ModeHandsOn, ResumeSession: "x"}, {Mode: model.ModeAuto, Pipeline: checkPipeline}},
	} {
		for i := range runs {
			require.Equal(t, want, startsRound(&runs[i]), "%+v", runs[i])
		}
	}
}
