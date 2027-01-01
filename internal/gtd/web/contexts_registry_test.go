package web

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/gtd"
)

// TestContextItems_JoinsRegistry: rows in use keep their order and get
// their description; a registered context with no open task is added in
// name order; merge targets are the other registered contexts; a tag not in the
// registry is shown but not editable.
func TestContextItems_JoinsRegistry(t *testing.T) {
	rows := []gtd.ContextRow{{TagCount: gtd.TagCount{Key: "gpu-box", Available: 2}, Open: 3}, {TagCount: gtd.TagCount{Key: "legacy"}, Open: 1}}
	reg := []contexts.Context{{Name: "gpu-box", Description: "the GPU box"}, {Name: "computer", NeedsDescription: true}, {Name: "gpu-box/fan", Description: "the fan"}}
	got := contextItems(rows, reg, nil)
	assert.Len(t, got, 4)
	assert.Equal(t, []string{"computer", "gpu-box", "gpu-box/fan", "legacy"}, []string{got[0].Key, got[1].Key, got[2].Key, got[3].Key})
	assert.True(t, got[0].NeedsDescription)
	assert.Equal(t, 0, got[0].Open)
	assert.Equal(t, "the GPU box", got[1].Description)
	assert.Equal(t, []string{"computer", "gpu-box/fan"}, got[1].Others)
	assert.Equal(t, 1, got[2].Depth, "a nested registry-only context keeps its indent")
	assert.False(t, got[3].Registered, "legacy is not in the registry")
}

// TestContextDesc_EscapesAgentText: descriptions come from agents.
func TestContextDesc_EscapesAgentText(t *testing.T) {
	var b strings.Builder
	it := CtxItem{ContextRow: gtd.ContextRow{TagCount: gtd.TagCount{Key: "x"}}, Registered: true,
		Description: `<img src=x onerror=alert(1)><script>alert(1)</script>`}
	require.NoError(t, contextDesc(it).Render(context.Background(), &b))
	assert.NotContains(t, b.String(), "<img")
	assert.NotContains(t, b.String(), "<script>")
	assert.Contains(t, b.String(), "&lt;img")
}
