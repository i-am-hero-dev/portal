package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/browserwalk"
)

func TestQAWalk_ThePinnedCommitIsBuilt(t *testing.T) {
	s := newQAStage(t).work()
	sha := s.run.QA.SHA
	assert.NotEqual(t, sha, run(t, s.origin, "rev-parse", "HEAD"), "main went on")
	assert.Equal(t, []string{"make gen at " + sha, "make app at " + sha}, s.built, "the build of that commit, without its tests")
	require.Len(t, s.hub.posts, 1)
	res := s.hub.result(t, 0)
	assert.Equal(t, sha, res.Commit, "what the app said, not the walker")
	assert.Empty(t, res.NotRun)
	assert.Len(t, res.Walked, 2)
	require.Len(t, res.Findings, 1)
	assert.Empty(t, res.Findings[0].Key)
	assert.Empty(t, s.reason())
	s.assertClean()
}

func TestQAWalk_TheWalkerSeesOnlyTheBriefAndTheBrowser(t *testing.T) {
	s := newQAStage(t).work()
	require.Len(t, s.agents, 1)
	a := s.agents[0]
	sb, routes, mcp, err := a.sandboxSpec()
	require.NoError(t, err)
	assert.Equal(t, []string{"gateway.example.com:443"}, sb.Network.Allow, "not the hub, and no host of the run")
	require.Len(t, routes, 1)
	assert.Equal(t, "anthropic", routes[0].Name)
	assert.Empty(t, mcp)
	assert.Equal(t, "desk", filepath.Base(sb.Workspace.HostPath))
	for _, m := range sb.Mounts {
		assert.NotContains(t, m.HostPath, filepath.Join(runA, "app"))
		assert.NotContains(t, m.HostPath, filepath.Join(runA, "out"))
	}
	assert.Len(t, sb.Mounts, 1, "its own config and nothing else")
	args := strings.Join(a.claudeArgs(mcp), " ")
	assert.Contains(t, args, "WebSearch,WebFetch")
	assert.Contains(t, args, "--model claude-sonnet-5-6")
	assert.Contains(t, a.Prompt(), "THE CONTRACT")
	for _, secret := range []string{s.run.QA.SHA, s.run.QA.SHA[:8], "alice/portal", "imh_secret"} {
		assert.NotContains(t, a.Prompt()+args, secret)
	}
	all := strings.Join(s.calls, "\n")
	assert.Contains(t, all, "network connect --alias web "+checkPrefix+runA+"-qa-walk c0ffee")
	assert.Contains(t, all, "--network "+checkPrefix+runA+"-qa-walk --init", "the browser is not in the network of the database")
}

func TestQAWalk_ARoleThatCannotSignIn(t *testing.T) {
	s := newQAStage(t)
	s.said = func(at string) []browserwalk.SignedIn {
		return []browserwalk.SignedIn{{Role: "owner", Identity: identity(at, "u1", "owner")}, {Role: "member", Error: "POST /demo?as=member answered 404"}}
	}
	s.work()
	assert.Empty(t, s.agents, "nobody walks")
	require.Len(t, s.hub.posts, 1)
	res := s.hub.result(t, 0)
	assert.Contains(t, res.NotRun, "the role member could not sign in")
	assert.Empty(t, res.Findings)
	assert.Contains(t, s.reason(), "member")
	s.assertClean()
}

func TestQAWalk_ACommitThatIsNotOnTheDefaultBranch(t *testing.T) {
	s := newQAStage(t)
	run(t, s.origin, "checkout", "-q", "-b", "side")
	s.run.QA.SHA = commitFile(t, s.origin, "x.txt", "x", "not merged")
	run(t, s.origin, "checkout", "-q", "main")
	s.work()
	assert.Empty(t, s.built)
	assert.Contains(t, s.hub.result(t, 0).NotRun, "not on the default branch")
}

// The walker owns its folder. What it leaves there in place of the result is not read, and
// does not hold the runner.
func TestQAWalk_SomethingElseInPlaceOfTheResult(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.json")
	require.NoError(t, os.WriteFile(secret, []byte(goodResult), 0o600))
	for name, leave := range map[string]func(path string) error{
		"a named pipe": func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"a link":       func(path string) error { return os.Symlink(secret, path) },
		"a folder":     func(path string) error { return os.Mkdir(path, 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newQAStage(t)
			s.write = ""
			s.loop.StartAgent = func(ctx context.Context, a *AgentRun) (<-chan error, func(), error) {
				if a.GoOn == "" {
					assert.NoError(t, leave(filepath.Join(a.Workspace, resultFile)))
				}
				return s.agent(ctx, a)
			}
			s.work()
			require.Len(t, s.hub.posts, 1)
			assert.Contains(t, s.hub.result(t, 0).NotRun, "there is no file result.json")
			s.assertClean()
		})
	}
}
