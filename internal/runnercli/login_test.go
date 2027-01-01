package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// loginMachine is a machine with two logins: personal (the default the owner
// set) and work, plus the folder Claude itself uses.
type loginMachine struct {
	home, personal, work string
	cfg                  *Config
}

func newLoginMachine(t *testing.T) loginMachine {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	m := loginMachine{home: home, personal: filepath.Join(home, "claude-personal"), work: filepath.Join(home, "claude-work")}
	require.NoError(t, os.Mkdir(m.personal, 0o700))
	require.NoError(t, os.Mkdir(m.work, 0o700))
	m.cfg = &Config{Profiles: []ProfileEntry{{Name: "personal", Dir: m.personal}, {Name: "work", Dir: m.work}}, DefaultProfile: "personal"}
	return m
}

// startHandsOn runs one hands-on run with the login picked (or not) on a
// loop that has cfg and returns the herdr calls and the last report.
func startHandsOn(t *testing.T, cfg *Config, profile string) string {
	t.Helper()
	calls, _ := startHandsOnReports(t, cfg, profile)
	return calls
}

// failure is the reason of the run's refusing report, "" when it was not refused.
func failure(reps []proto.Report) string {
	for i := range reps {
		r := &reps[i]
		if r.State == model.RunExited && r.Error != "" {
			return r.Error
		}
	}
	return ""
}

func startHandsOnReports(t *testing.T, cfg *Config, profile string) (calls string, reps []proto.Report) {
	t.Helper()
	hub := &autoHub{run: &proto.Run{ID: runA, TaskKey: "HERO-9", Mode: model.ModeHandsOn, Profile: profile}}
	fh := &fakeHerdr{}
	l := newLoop(t, hub.mock(t))
	l.Beat = 5 * time.Millisecond
	l.Cfg.Profiles, l.Cfg.DefaultProfile = cfg.Profiles, cfg.DefaultProfile
	l.Herdr = &Herdr{Run: fh.run}
	l.HerdrPoll = time.Millisecond
	runUntil(t, l, func() bool {
		s := hub.last().State
		return s == model.RunCleaned
	})
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return fh.joined(), append([]proto.Report(nil), hub.reports...)
}

// A session started without a choice runs on the default login; one start
// picked on another login runs there, and the next start is on the default.
func TestHandsOn_StartsOnTheDefaultLoginOrThePickedOne(t *testing.T) {
	m := newLoginMachine(t)

	calls := startHandsOn(t, m.cfg, "")
	assert.Contains(t, calls, `--argv ["env","-u","CLAUDE_CONFIG_DIR","CLAUDE_CONFIG_DIR=`+m.personal+`","claude",`, "no choice: the default login")

	calls = startHandsOn(t, m.cfg, "work")
	assert.Contains(t, calls, `"CLAUDE_CONFIG_DIR=`+m.work+`","claude",`, "the picked login")
	assert.NotContains(t, calls, m.personal)

	calls = startHandsOn(t, m.cfg, "")
	assert.Contains(t, calls, `"CLAUDE_CONFIG_DIR=`+m.personal+`"`, "the pick was for one start only")
}

// Claude answers "not logged in" when CLAUDE_CONFIG_DIR names ~/.claude, so
// the variable is removed for that folder and not set.
func TestHandsOn_TheClaudeFolderIsStartedWithoutTheVariable(t *testing.T) {
	m := newLoginMachine(t)
	require.NoError(t, os.Mkdir(filepath.Join(m.home, ".claude"), 0o700))
	calls := startHandsOn(t, &Config{}, "")
	assert.Contains(t, calls, `--argv ["env","-u","CLAUDE_CONFIG_DIR","claude",`)
	assert.NotContains(t, calls, "CLAUDE_CONFIG_DIR=")
}

// A gone folder refuses the start with the reason; nothing falls back to
// another login and herdr is never asked to open anything.
func TestHandsOn_AGoneFolderRefusesTheStart(t *testing.T) {
	m := newLoginMachine(t)
	require.NoError(t, os.RemoveAll(m.personal))

	calls, reps := startHandsOnReports(t, m.cfg, "")
	why := failure(reps)
	assert.Contains(t, why, `the folder of the Claude profile "personal" is gone`)
	assert.NotContains(t, why, m.home, "no path goes to the hub")
	assert.NotContains(t, calls, "space.new", "nothing started")

	calls, reps = startHandsOnReports(t, m.cfg, "nope")
	assert.Contains(t, failure(reps), `no Claude profile named "nope"`)
	assert.NotContains(t, calls, "space.new")

	// The folder Claude itself uses, gone too.
	_, reps = startHandsOnReports(t, &Config{}, "")
	assert.Contains(t, failure(reps), "default Claude folder")
}

func TestConfig_DefaultProfileIsMarkedInHello(t *testing.T) {
	m := newLoginMachine(t)
	require.NoError(t, os.Mkdir(filepath.Join(m.home, ".claude"), 0o700))
	names := func(c *Config) string {
		ps := c.ClaudeProfiles(os.Getenv, m.home)
		return c.defaultProfileName(ps, os.Getenv, m.home)
	}
	assert.Equal(t, "personal", names(m.cfg), "the owner's choice")
	m.cfg.DefaultProfile = ""
	assert.Equal(t, "default", names(m.cfg), "else the folder Claude itself uses")
	t.Setenv("CLAUDE_CONFIG_DIR", m.work)
	assert.Equal(t, "work", names(m.cfg), "CLAUDE_CONFIG_DIR wins over ~/.claude")
}

// A take-over copies the agent's session into the login the owner picked,
// from the default folder where the run filed it.
func TestSessionInLogin_CopiesIntoThePickedLogin(t *testing.T) {
	m := newLoginMachine(t)
	owner := filepath.Join(m.home, ".claude")
	t.Setenv("CLAUDE_CONFIG_DIR", owner)
	const cwd = "/srv/runs/HERO-1"
	require.NoError(t, keepSessionInto(t, owner, cwd))

	require.NoError(t, m.cfg.sessionInLogin(m.work, cwd, sess))
	b, err := os.ReadFile(filepath.Join(m.work, "projects", projectDirName(cwd), sess+".jsonl"))
	require.NoError(t, err)
	assert.Equal(t, `{"x":1}`, string(b))
	require.NoError(t, m.cfg.sessionInLogin(m.work, cwd, sess), "already there: nothing to do")
	require.NoError(t, m.cfg.sessionInLogin(owner, cwd, sess), "the default login needs no copy")
	require.Error(t, m.cfg.sessionInLogin(m.personal, "/other", sess), "no session anywhere: refused")
}

func keepSessionInto(t *testing.T, owner, cwd string) error {
	t.Helper()
	require.NoError(t, os.MkdirAll(owner, 0o700))
	return new(Config).keepSession(runConfig(t, cwd), cwd, sess)
}

func TestProfileDefault_SetsAndClears(t *testing.T) {
	m := newLoginMachine(t)
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(m.home, "runner.json"))
	require.NoError(t, SaveConfig(&Config{Hub: "https://iamhero.dev", RunnerID: "r1", Name: "mac", Profiles: m.cfg.Profiles}))
	var out nopWriter
	require.NoError(t, ProfileDefault(&out, "WORK"))
	cfg, err := LoadConfig()
	require.NoError(t, err)
	assert.Equal(t, "work", cfg.DefaultProfile)
	require.Error(t, ProfileDefault(&out, "nope"))
	require.NoError(t, ProfileRemove(&out, "work"))
	cfg, err = LoadConfig()
	require.NoError(t, err)
	assert.Empty(t, cfg.DefaultProfile, "removing the default profile clears it")
	require.NoError(t, ProfileDefault(&out, "-"))
}

type nopWriter struct{}

func (*nopWriter) Write(p []byte) (int, error) { return len(p), nil }

// The owner's request from the runners page changes the default and the
// config read back reports it; a profile this machine does not have changes
// nothing.
func TestApplyDefaultRequest(t *testing.T) {
	m := newLoginMachine(t)
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(m.home, "runner.json"))
	cfg := &Config{Hub: "https://iamhero.dev", RunnerID: "r1", Name: "mac", Profiles: m.cfg.Profiles, DefaultProfile: "personal"}
	require.NoError(t, SaveConfig(cfg))

	got, ans := applyDefaultRequest(cfg, "work", zap.NewNop())
	assert.Equal(t, "work", got.DefaultProfile)
	assert.Equal(t, &model.DefaultChange{Profile: "work", Applied: true}, ans)
	_, again := applyDefaultRequest(got, "work", zap.NewNop())
	assert.True(t, again.Applied, "asked again after a crash: same answer")
	saved, err := LoadConfig()
	require.NoError(t, err)
	assert.Equal(t, "work", saved.DefaultProfile)

	got, ans = applyDefaultRequest(got, "nope", zap.NewNop())
	assert.Equal(t, "work", got.DefaultProfile, "an unknown profile changes nothing")
	assert.False(t, ans.Applied)
	assert.Contains(t, ans.Reason, "no profile named")
}
