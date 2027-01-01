package mcpserver

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
)

// listed returns the names tools/list gives the holder of tok, and its size.
func listed(t *testing.T, s *Server, tok *model.Token) (names []string, size int) {
	t.Helper()
	req := httptest.NewRequestWithContext(tokenhandlers.WithToken(context.Background(), tok), http.MethodPost, "/mcp", strings.NewReader(listTools))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	var out struct {
		Result struct {
			Tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				InputSchema json.RawMessage `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	for _, tool := range out.Result.Tools {
		names = append(names, tool.Name)
		size += len(tool.Name) + len(tool.Description) + len(tool.InputSchema)
	}
	return names, size
}

// The agent pays for every tool it is told of, in each request.
func TestToolList_ARoleSeesOnlyItsTools(t *testing.T) {
	t.Parallel()
	s := fullServer(t)
	all, whole := listed(t, s, &model.Token{})
	require.Greater(t, len(all), 80)
	for name, tc := range map[string]struct {
		role string
		want []string
	}{
		"orchestrator": {model.RoleOrchestrator, slices.Sorted(maps.Keys(orchestratorTools))},
		"reviewer":     {model.RoleReviewer, slices.Sorted(maps.Keys(reviewerTools))},
		"unknown":      {"gardener", nil},
	} {
		got, size := listed(t, s, &model.Token{RunID: "r1", RunRole: tc.role})
		t.Log(name, len(got), "tools,", size, "of", whole, "bytes")
		assert.Equal(t, tc.want, got, name)
	}
	work, _ := listed(t, s, &model.Token{RunID: "r1"})
	assert.Equal(t, all, work, "a run that works on its task is not asked here")
	again, _ := listed(t, s, &model.Token{})
	assert.Equal(t, all, again, "nobody else loses a tool")
}

// The settings of an orchestrator are offered to the key that may change them.
func TestToolList_OrchestratorSettings(t *testing.T) {
	t.Parallel()
	s := fullServer(t)
	manager := &model.Token{Role: model.KeyProjectManager, Scopes: model.RoleScopes(model.KeyProjectManager)}
	names, _ := listed(t, s, manager)
	assert.Contains(t, names, toolOrchestratorSettings)
	assert.Contains(t, names, toolUpdateOrchestrator)
	assert.Contains(t, names, toolRebuild)
	for _, tok := range []*model.Token{{Scopes: []string{model.ScopeTasksWrite}}, {RunID: "r1", Role: model.KeyProjectManager, Scopes: manager.Scopes}, {RunID: "r1", RunRole: model.RoleOrchestrator}} {
		names, _ = listed(t, s, tok)
		assert.NotContains(t, names, toolOrchestratorSettings)
		assert.NotContains(t, names, toolUpdateOrchestrator)
		assert.NotContains(t, names, toolRebuild)
	}
}
