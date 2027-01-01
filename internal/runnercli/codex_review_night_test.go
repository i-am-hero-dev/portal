//go:build night

package runnercli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A task's commit is in the project's second repo; the third cannot be read here.
func TestCloneForReview_EveryRepoOfTheProject(t *testing.T) {
	shop, tools := gitRepo(t), gitRepo(t)
	run(t, tools, "-c", "user.name=alice", "-c", "user.email=alice@example.com", "commit", "--quiet", "--allow-empty", "-m", "only in the tools")
	sha := run(t, tools, "rev-parse", "HEAD")
	w := &Workspace{Cfg: &Config{DataDir: t.TempDir(), Repos: map[string]string{"acme/shop": shop, "acme/tools": tools, "acme/gone": filepath.Join(t.TempDir(), "gone")}}}
	scratch := t.TempDir()
	r := &proto.Run{ID: "r", TaskKey: "DEMO-1", Repos: []string{"acme/shop", "acme/gone", "acme/tools"}, ReviewTasks: []string{"DEMO-2"}}
	require.NoError(t, w.cloneForReview(t.Context(), r, scratch, &rateWait{log: zap.NewNop()}))
	require.Equal(t, sha, run(t, scratch+"/acme__tools", "rev-parse", "HEAD"))
	require.Contains(t, run(t, scratch+"/acme__tools", "show", sha), "only in the tools")
	require.NoDirExists(t, scratch+"/acme__gone")

	p := codexPrompt(r)
	require.Contains(t, p, "(acme/shop in acme__shop, acme/tools in acme__tools)")
	require.Contains(t, p, "could not read them: acme/gone.")

	// Two hosts can have a repo of the same name; the hub sends the name only.
	scratch = t.TempDir()
	r = &proto.Run{ID: "r", TaskKey: "DEMO-1", Repos: []string{"acme/shop", "acme/shop", "acme/tools"}, ReviewTasks: []string{"DEMO-2"}}
	require.NoError(t, w.cloneForReview(t.Context(), r, scratch, &rateWait{log: zap.NewNop()}))
	require.Equal(t, run(t, shop, "rev-parse", "main"), run(t, scratch+"/acme__shop", "rev-parse", "HEAD"))
	require.Contains(t, codexPrompt(r), "(acme/shop in acme__shop, acme/tools in acme__tools)")
	require.NotContains(t, codexPrompt(r), "Not cloned")

	require.Error(t, w.cloneOne(t.Context(), "r", "acme/shop", scratch), "the folder is taken")
	require.DirExists(t, scratch+"/acme__shop/.git", "a failed try leaves the clone that was there")

	r = &proto.Run{ID: "r", Repos: []string{"acme/gone", "acme/shop"}}
	require.Error(t, w.cloneForReview(t.Context(), r, t.TempDir(), &rateWait{log: zap.NewNop()}), "without the main repo there is no review")
}

// A review whose code cannot be cloned starts no session and leaves no folder.
func TestCodexReview_FailedCloneLeavesNothing(t *testing.T) {
	if os.Getenv("IAMHERO_TEST_CODEX") != "1" {
		t.Skip("requires Codex and a user service manager")
	}
	dir, err := os.MkdirTemp(*codexTestDir, "ihf-")
	require.NoError(t, err)
	defer os.RemoveAll(dir)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "codex", "home"), 0o700))
	instance, err := ensureCodex(t.Context(), dir)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, stopDaemon(context.WithoutCancel(t.Context()), "dev.iamhero.codex."+instance))
	}()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	defer srv.Close()
	hub, log := NewClient(srv.URL, "paired"), zaptest.NewLogger(t)
	cfg := &Config{DataDir: dir, CodexSessions: true, Repos: map[string]string{"acme/shop": filepath.Join(dir, "gone")}}
	pool := &keeperPool{}
	_, release := openKeeperPool(t.Context(), hub, cfg, log, pool)
	defer release()
	r := &proto.Run{ID: bson.NewObjectID().Hex(), LeaseEpoch: 3, Pipeline: model.CodexPipeline, TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-2"}, MCPToken: "t"}
	l := &Loop{Hub: hub, Cfg: cfg, Log: log, Beat: time.Second, HubURL: srv.URL, keepers: pool}
	require.ErrorContains(t, l.createHosted(proto.WithLeaseEpoch(t.Context(), 3), r), "is gone")
	require.NoDirExists(t, filepath.Join(dir, "runs", r.ID))
	require.Empty(t, hub.serversOf(r.ID))
}
