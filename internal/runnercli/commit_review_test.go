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

func commitFile(t *testing.T, dir, name, text, msg string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", msg)
	return run(t, dir, "rev-parse", "HEAD")
}

// github is a repo with a main branch, and the owner's checkout of it.
func github(t *testing.T) (origin, checkout string) {
	t.Helper()
	origin = gitRepo(t)
	commitFile(t, origin, "CLAUDE.md", "rule: tabs", "rules")
	commitFile(t, origin, "web/AGENTS.md", "rule: no inline scripts", "web rules")
	checkout = filepath.Join(t.TempDir(), "checkout")
	run(t, origin, "clone", "-q", origin, checkout)
	return origin, checkout
}

func reviewRun(sha string, commits ...string) *proto.Run {
	return &proto.Run{
		ID: runA, TaskKey: "DEMO-1", Title: "Add a page", TaskData: "S1 the page opens", Mode: model.ModeAuto, Pipeline: model.ReviewPipeline,
		EndpointBase: "https://gateway.example.com", EndpointKey: "ck-12345678",
		Review: &proto.ReviewJob{Repo: "alice/portal", SHA: sha, Commits: commits, Kind: "check", Model: "claude-sonnet-5-6"},
	}
}

// The reviewer's box has no way to iamhero.
func TestCommitReview_SandboxHasNoIamheroServer(t *testing.T) {
	a := &AgentRun{Run: reviewRun("x"), Endpoint: HostEndpoint{Base: "https://gateway.example.com", Key: "ck-12345678"}, HubURL: "https://hub.example.com"}
	_, routes, cfg, err := a.sandboxSpec()
	require.NoError(t, err)
	assert.Empty(t, cfg)
	assert.NotContains(t, a.claudeArgs(cfg), "--mcp-config")
	assert.Contains(t, a.claudeArgs(cfg), "--strict-mcp-config", "and none of the repo's own servers")
	require.Len(t, routes, 1)
	assert.Equal(t, "anthropic", routes[0].Name)
}
