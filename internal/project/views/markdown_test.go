package views

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/utc"
)

// Project descriptions are agent-written: payloads must not come out live.
func TestDescHTML_EscapesPayloads(t *testing.T) {
	out := descHTML("**bold** <img src=x onerror=alert(1)> <script>alert(1)</script> [x](javascript:alert(1)) [n](obsidian://open?vault=v&file=f) [bad](obsidian://new?vault=v&file=f&content=x)")
	assert.Contains(t, out, "<strong>bold</strong>")
	assert.NotContains(t, out, "<img")
	assert.NotContains(t, out, "<script")
	assert.NotContains(t, out, "javascript:")
	assert.Contains(t, out, `href="obsidian://open?vault=v&amp;file=f"`)
	assert.NotContains(t, out, "obsidian://new")
}

// The overview is agent-written too and goes through the same renderer;
// the page must not turn payloads into live markup.
func TestProjectDetail_OverviewEscapesPayloads(t *testing.T) {
	now := utc.Now()
	p := &model.Project{
		ID: bson.NewObjectID(), Name: "P", Key: "P",
		Overview:          "state <img src=x onerror=alert(1)> <script>alert(1)</script> [x](javascript:alert(1))",
		OverviewUpdatedAt: &now,
	}
	var sb strings.Builder
	require.NoError(t, ProjectDetailPage(p, false).Render(context.Background(), &sb))
	out := sb.String()
	assert.Contains(t, out, "overview")
	assert.Contains(t, out, "updated ")
	assert.NotContains(t, out, "<img src=x")
	assert.NotContains(t, out, "<script>alert")
	assert.NotContains(t, out, "javascript:")
}

// An empty overview renders no panel (one-line empty-state rule).
func TestProjectDetail_EmptyOverviewNotRendered(t *testing.T) {
	p := &model.Project{ID: bson.NewObjectID(), Name: "P", Key: "P"}
	var sb strings.Builder
	require.NoError(t, ProjectDetailPage(p, false).Render(context.Background(), &sb))
	assert.NotContains(t, sb.String(), ">overview")
}
