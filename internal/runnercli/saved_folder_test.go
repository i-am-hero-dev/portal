package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// startSaved runs a scheduled start in folder on m and returns the herdr
// calls and the reports.
func startSaved(t *testing.T, m loginMachine, r *proto.Run) (string, []proto.Report) {
	t.Helper()
	r.ID, r.TaskKey, r.Mode = runA, "DEMO-1", model.ModeHandsOn
	hub, fh := &autoHub{run: r}, &fakeHerdr{}
	l := newLoop(t, hub.mock(t))
	l.Beat, l.HerdrPoll = 5*time.Millisecond, time.Millisecond
	l.Cfg.Profiles, l.Cfg.DefaultProfile = m.cfg.Profiles, m.cfg.DefaultProfile
	l.Herdr = &Herdr{Run: fh.run}
	runUntil(t, l, func() bool { return hub.last().State == model.RunCleaned })
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return fh.joined(), append([]proto.Report(nil), hub.reports...)
}

func TestScheduledStart_OpensTheSavedFolder(t *testing.T) {
	m := newLoginMachine(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	mine := filepath.Join(dir, "mine.txt")
	require.NoError(t, os.WriteFile(mine, []byte("x"), 0o600))

	calls, reps := startSaved(t, m, &proto.Run{Start: &proto.Start{Folder: dir, Prompt: "Scheduled:\nrun\x1b the \u202ejob"}})
	assert.Contains(t, calls, " --folder "+dir+" --argv")
	assert.Contains(t, calls, `"CLAUDE_CONFIG_DIR=`+m.personal+`","claude","--session-id"`, "the machine's default login")
	assert.Contains(t, calls, `"--permission-mode","default"] --focus false --task Scheduled:`+"\nrun the job\n", "the message is the whole prompt, without control characters")
	assert.Empty(t, failure(reps))
	folder := ""
	for i := range reps {
		if reps[i].Folder != "" {
			folder = reps[i].Folder
		}
	}
	assert.Equal(t, dir, folder, "the run shows where it is")
	assert.FileExists(t, mine, "the cleanup leaves the saved folder alone")
}

func TestScheduledStart_ResumeOpensTheSameFolderWithoutAPrompt(t *testing.T) {
	m := newLoginMachine(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	calls, _ := startSaved(t, m, &proto.Run{ResumeSession: "0a1b2c3d-1111-4222-8333-444455556666", Start: &proto.Start{Folder: dir, Prompt: "again"}})
	assert.Contains(t, calls, " --folder "+dir+" --argv")
	assert.Contains(t, calls, `"--resume","0a1b2c3d`)
	assert.NotContains(t, calls, "--task")
}

func TestScheduledStart_RefusedWithTheReason(t *testing.T) {
	m := newLoginMachine(t)
	calls, reps := startSaved(t, m, &proto.Run{Start: &proto.Start{Folder: filepath.Join(m.home, "gone")}})
	assert.Contains(t, failure(reps), "not on this machine any more")
	assert.NotContains(t, calls, "space.new")

	require.NoError(t, os.RemoveAll(m.personal))
	calls, reps = startSaved(t, m, &proto.Run{Start: &proto.Start{Folder: m.home}})
	assert.Contains(t, failure(reps), `the folder of the Claude profile "personal" is gone`)
	assert.NotContains(t, calls, "space.new")
}

func TestSavedFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	data, work, file, link := filepath.Join(root, "data"), filepath.Join(root, "data-work"), filepath.Join(root, "f"), filepath.Join(root, "link")
	run := filepath.Join(data, "runs", "x")
	require.NoError(t, os.MkdirAll(run, 0o700))
	require.NoError(t, os.Mkdir(work, 0o700))
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	require.NoError(t, os.Symlink(run, link))

	got, err := savedFolder(work, data)
	require.NoError(t, err)
	assert.Equal(t, work, got)
	for _, bad := range []string{"", "work", root + "/data/../data-work", file, data, run, link} {
		_, err := savedFolder(bad, data)
		assert.Error(t, err, bad)
	}
}

func TestBoxFolder(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv("HOME", home)
	config := filepath.Join(home, "etc", "app")
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(config, "runner.json"))
	cfg := &Config{DataDir: filepath.Join(home, "disk", "data")}
	project, colon := filepath.Join(home, "project"), filepath.Join(home, "a:b")
	for _, d := range []string{cfg.DataDir, config, project, colon} {
		require.NoError(t, os.MkdirAll(d, 0o700))
	}
	link := filepath.Join(home, "link")
	require.NoError(t, os.Symlink(home, link))

	got, err := boxFolder(project, cfg)
	require.NoError(t, err)
	assert.Equal(t, project, got)
	for _, bad := range []string{"/", filepath.Dir(home), home, link, filepath.Dir(cfg.DataDir), config, filepath.Dir(config), colon, filepath.Join(home, "gone")} {
		_, err = boxFolder(bad, cfg)
		assert.Error(t, err, bad)
	}

	_, err = boxFolder(cfg.DataDir, cfg)
	require.ErrorContains(t, err, "earlier run of the runner")

	l := &Loop{Cfg: cfg}
	work, err := l.hostedFolder(t.Context(), &proto.Run{ID: runA, Start: &proto.Start{Folder: project}})
	require.NoError(t, err)
	assert.Equal(t, project, work)
	assert.NoDirExists(t, filepath.Join(cfg.DataDir, "runs"), "no folder of its own")
	require.NoError(t, os.Remove(project))
	_, err = l.hostedLaunch(t.Context(), &proto.Run{ID: runA, Start: &proto.Start{Folder: project}}, "id", project)
	require.ErrorContains(t, err, "not on this machine any more", "a retry does not make the folder again")
}
