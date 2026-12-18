package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// deliverHub records delivery calls; token "" means the App has no access.
type deliverHub struct {
	token     string
	opened    []*proto.OpenPRRequest
	delivered []*proto.Delivery
}

func (h *deliverHub) PushToken(context.Context, string, string) (string, error) {
	if h.token == "" {
		return "", errors.New("the iamhero GitHub App has no access to this repo")
	}
	return h.token, nil
}

func (h *deliverHub) OpenPR(_ context.Context, _ string, req *proto.OpenPRRequest) (*proto.Delivery, error) {
	h.opened = append(h.opened, req)
	return &proto.Delivery{Repo: req.Repo, Branch: req.Head, By: "app:iamhero", PRURL: "https://github.com/" + req.Repo + "/pull/7", PRNumber: 7}, nil
}

func (h *deliverHub) Deliver(_ context.Context, _ string, d *proto.Delivery) error {
	h.delivered = append(h.delivered, d)
	return nil
}

// deliverSetup: a checkout with origin/main, a run folder with one commit
// on hero/HERO-1, and a local bare repo standing in for github.com.
func deliverSetup(t *testing.T) (*Workspace, Folders, string) {
	t.Helper()
	checkout := gitRepo(t)
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	remote := t.TempDir()
	bare := filepath.Join(remote, "tggo", "iamhero.dev.git")
	require.NoError(t, os.MkdirAll(bare, 0o700))
	run(t, bare, "init", "-q", "--bare")
	old := githubURL
	githubURL = "file://" + remote + "/"
	t.Cleanup(func() { githubURL = old })

	ws := newWorkspace(t, checkout)
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(f.Main(), "work.txt"), []byte("done"), 0o600))
	run(t, f.Main(), "add", "work.txt")
	run(t, f.Main(), "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "work")
	return ws, f, bare
}

// fakeGH answers like a logged-in gh with push access; prs lists open PRs.
func fakeGH(t *testing.T, loggedIn bool) *[]string {
	t.Helper()
	var calls []string
	old := GH
	created := false
	GH = func(_ context.Context, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		switch {
		case !loggedIn:
			return "", errors.New("not logged in")
		case args[0] == "api" && args[1] == "user":
			return "tggo", nil
		case args[0] == "api":
			return "true", nil
		case args[0] == "pr" && args[1] == "create":
			created = true
			return "https://github.com/tggo/iamhero.dev/pull/5", nil
		case args[0] == "pr" && args[1] == "list" && created:
			return `[{"number":5,"url":"https://github.com/tggo/iamhero.dev/pull/5"}]`, nil
		case args[0] == "pr" && args[1] == "list":
			return `[]`, nil
		}
		return "", errors.New("unexpected gh call")
	}
	t.Cleanup(func() { GH = old })
	return &calls
}

func TestDeliver_GHOpensThePRAsItsUser(t *testing.T) {
	ws, f, bare := deliverSetup(t)
	calls := fakeGH(t, true)
	hub := &deliverHub{token: "app-token"}
	stuck, errs := ws.deliver(context.Background(), hub, "r1", "Fix login", f)
	require.Empty(t, errs)
	require.Zero(t, stuck, "delivered: the run may go to review")
	require.Len(t, hub.delivered, 1)
	d := hub.delivered[0]
	require.Equal(t, "gh:tggo", d.By)
	require.Equal(t, 5, d.PRNumber)
	require.Empty(t, d.NeedsPR)
	require.Empty(t, hub.opened, "the App is not used when gh works")
	require.NotEmpty(t, run(t, bare, "rev-parse", "refs/heads/hero/HERO-1"), "the branch was pushed")
	require.Contains(t, strings.Join(*calls, "\n"), "--title HERO-1: Fix login")
}

func TestDeliver_AppWhenGHIsOut(t *testing.T) {
	ws, f, bare := deliverSetup(t)
	fakeGH(t, false)
	hub := &deliverHub{token: "app-token"}
	stuck, errs := ws.deliver(context.Background(), hub, "r1", "", f)
	require.Empty(t, errs)
	require.Zero(t, stuck)
	require.Len(t, hub.opened, 1)
	require.Equal(t, &proto.OpenPRRequest{Repo: "tggo/iamhero.dev", Head: "hero/HERO-1", Base: "main"}, hub.opened[0])
	require.Equal(t, "app:iamhero", hub.delivered[0].By)
	require.NotEmpty(t, run(t, bare, "rev-parse", "refs/heads/hero/HERO-1"))
}

func TestDeliver_NeedsPRWhenNothingWorks(t *testing.T) {
	ws, f, _ := deliverSetup(t)
	fakeGH(t, false)
	hub := &deliverHub{}
	stuck, errs := ws.deliver(context.Background(), hub, "r1", "", f)
	require.Empty(t, errs)
	require.Equal(t, 1, stuck, "needs PR: the run must not go to review (HERO-282)")
	d := hub.delivered[0]
	require.Empty(t, d.PRURL)
	require.Contains(t, d.NeedsPR, "needs PR")
	require.Contains(t, d.NeedsPR, "gh: not logged in")
	require.Contains(t, d.NeedsPR, "App: the iamhero GitHub App has no access")
}

func TestDeliver_NothingWithoutNewCommits(t *testing.T) {
	checkout := gitRepo(t)
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	ws := newWorkspace(t, checkout)
	f, err := ws.Prepare(context.Background(), "r1", "HERO-1", []string{"tggo/iamhero.dev"})
	require.NoError(t, err)
	hub := &deliverHub{}
	stuck, errs := ws.deliver(context.Background(), hub, "r1", "", f)
	require.Empty(t, errs)
	require.Zero(t, stuck)
	require.Empty(t, hub.delivered)
}

// A branch that touches .github/ is not pushed by the runner: the run is
// marked "needs owner push" and the remote gets nothing (HERO-263).
func TestDeliver_GuardedPathsAreNotPushed(t *testing.T) {
	for _, guarded := range []string{".github/workflows/ci.yml", ".iamhero/recipe.yml", ".claude/settings.json", "docs/CODEOWNERS"} {
		ws, f, bare := deliverSetup(t)
		calls := fakeGH(t, true)
		require.NoError(t, os.MkdirAll(filepath.Join(f.Main(), filepath.Dir(guarded)), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(f.Main(), guarded), []byte("x"), 0o600))
		run(t, f.Main(), "add", "-f", guarded)
		run(t, f.Main(), "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "sneaky")
		hub := &deliverHub{token: "app-token"}
		stuck, errs := ws.deliver(context.Background(), hub, "r1", "", f)
		require.Empty(t, errs, guarded)
		require.Equal(t, 1, stuck, guarded)
		require.Len(t, hub.delivered, 1, guarded)
		require.Contains(t, hub.delivered[0].NeedsPR, "needs owner push", guarded)
		require.Contains(t, hub.delivered[0].NeedsPR, guarded)
		require.Empty(t, hub.delivered[0].PRURL)
		require.Empty(t, hub.opened, "the App is not asked either")
		require.Empty(t, *calls, "gh is not used")
		out, err := Git(context.Background(), bare, "rev-parse", "--verify", "-q", "refs/heads/hero/HERO-1")
		require.Error(t, err, "nothing pushed: %q", out)
	}
}

// A file added and removed again in a later commit is still in the history.
func TestGuardedChanges_SeesEveryCommit(t *testing.T) {
	ws, f, _ := deliverSetup(t)
	reg, err := ws.Reg.Find(f.Repos[0])
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(f.Main(), ".github"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(f.Main(), ".github", "w.yml"), []byte("x"), 0o600))
	run(t, f.Main(), "add", "-f", ".github/w.yml")
	run(t, f.Main(), "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "add")
	run(t, f.Main(), "rm", "-q", ".github/w.yml")
	run(t, f.Main(), "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "remove")
	hits, err := guardedChanges(context.Background(), reg.Checkout, "origin/main", reg.Branch)
	require.NoError(t, err)
	require.Equal(t, []string{".github/w.yml"}, hits)
	hits, err = guardedChanges(context.Background(), reg.Checkout, "origin/main", "no-such-branch")
	require.Error(t, err)
	require.Empty(t, hits)
}

func TestGitConfigEnv(t *testing.T) {
	require.Equal(t, []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=v"}, gitConfigEnv("a.b", "v"))
}

func (h *deliverHub) Handover(context.Context, string) error { return nil }

func (h *deliverHub) AttachFile(context.Context, string, string, []byte) error { return nil }
