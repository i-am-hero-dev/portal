package mcpserver

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/page"
)

// hasTool lists the tools of a server built from cfg and reports whether name is one.
func hasTool(t *testing.T, cfg *Config, name string) bool {
	t.Helper()
	quiet := quietConfig(t)
	cfg.Tasks, cfg.Comments, cfg.Projects, cfg.Logger = quiet.Tasks, quiet.Comments, quiet.Projects, quiet.Logger
	srv, err := New(cfg)
	require.NoError(t, err)
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := srv.mcp.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	for _, tl := range res.Tools {
		if tl.Name == name {
			return true
		}
	}
	return false
}

// Without a pages domain the page tool must not be offered: an agent would
// get a link to a feature that is switched off.
func TestPageTool_OnlyWithAPagesDomain(t *testing.T) {
	t.Parallel()
	assert.False(t, hasTool(t, &Config{Pages: &page.Service{}}, "page_upload_url"), "no PagesBaseURL")
	assert.False(t, hasTool(t, &Config{PagesBaseURL: "https://iamhero.page"}, "page_upload_url"), "no service")
	assert.True(t, hasTool(t, &Config{Pages: &page.Service{}, PagesBaseURL: "https://iamhero.page"}, "page_upload_url"))
}

// get_page_answers is offered together with page_upload_url and not without a pages domain.
func TestPageAnswersTool_OnlyWithAPagesDomain(t *testing.T) {
	t.Parallel()
	assert.False(t, hasTool(t, &Config{Pages: &page.Service{}}, "get_page_answers"))
	assert.True(t, hasTool(t, &Config{Pages: &page.Service{}, PagesBaseURL: "https://iamhero.page"}, "get_page_answers"))
}

// public_page_upload_url comes with the other page tools and only with a pages domain.
func TestPublicPageTool_OnlyWithAPagesDomain(t *testing.T) {
	t.Parallel()
	assert.False(t, hasTool(t, &Config{Pages: &page.Service{}}, "public_page_upload_url"))
	assert.True(t, hasTool(t, &Config{Pages: &page.Service{}, PagesBaseURL: "https://iamhero.page"}, "public_page_upload_url"))
}

// delete_page and list_public_pages come with the other page tools and only with a pages domain.
func TestPageManageTools_OnlyWithAPagesDomain(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"delete_page", "list_public_pages"} {
		assert.False(t, hasTool(t, &Config{Pages: &page.Service{}}, name), name)
		assert.True(t, hasTool(t, &Config{Pages: &page.Service{}, PagesBaseURL: "https://iamhero.page"}, name), name)
	}
}
