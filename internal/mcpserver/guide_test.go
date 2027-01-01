package mcpserver

import (
	"context"
	"regexp"
	"sort"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/public"
)

// toolNames lists every tool the fully configured server offers.
func toolNames(t *testing.T) []string {
	t.Helper()
	srv := fullServer(t)
	ct, st := mcp.NewInMemoryTransports()
	// Only the project manager's key sees all of them.
	manager := &model.Token{Role: model.KeyProjectManager, Scopes: model.RoleScopes(model.KeyProjectManager)}
	ctx := tokenhandlers.WithToken(context.Background(), manager)
	ss, err := srv.mcp.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(res.Tools))
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	sort.Strings(names)
	return names
}

// The guide is what agents learn from: every tool must have an example in
// it, and it must not show tools that do not exist.
func TestGuide_CoversEveryTool(t *testing.T) {
	t.Parallel()
	tools := toolNames(t)
	require.Contains(t, tools, "guide")

	called := map[string]bool{}
	for _, m := range regexp.MustCompile("`([a-z_]+) \\{").FindAllStringSubmatch(guideText, -1) {
		called[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`(?m)^([a-z_]+) \{`).FindAllStringSubmatch(guideText, -1) {
		called[m[1]] = true
	}
	for _, name := range tools {
		if name == "guide" {
			continue
		}
		assert.True(t, called[name], "guide.md has no call example for %s", name)
	}
	for name := range called {
		assert.Contains(t, tools, name, "guide.md shows %s, which is not a tool", name)
	}
}

func TestGuide_Topics(t *testing.T) {
	topics := guideTopics()
	for _, want := range []string{"basics", "workflow", "tasks", "reports", "review", "errors"} {
		assert.Contains(t, topics, want)
	}
	srv := &Server{}
	_, out, err := srv.guide(context.Background(), nil, GuideIn{Topic: "Workflow"})
	require.NoError(t, err)
	assert.Contains(t, out.Guide, "claim_task")
	assert.NotContains(t, out.Guide, "## reports", "one topic only")
	_, _, err = srv.guide(context.Background(), nil, GuideIn{Topic: "nope"})
	assert.Error(t, err)
}

// /llm.md is what an agent reads before it has any tool: it must name every
// tool the server offers.
func TestLLMDoc_CoversEveryTool(t *testing.T) {
	t.Parallel()
	doc := public.Document("https://iamhero.dev", GuideText())
	assert.Contains(t, doc, "https://iamhero.dev/mcp")
	for _, name := range toolNames(t) {
		assert.Contains(t, doc, name, "/llm.md does not mention tool %s", name)
	}
}
