package sessionrelay

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Whatever the user has in env_http_headers, and however they wrote it, the runner
// makes http_headers for a moment and leaves theirs as it is.
func TestCodexTools_TheUserHeadersDoNotMatter(t *testing.T) {
	for name, env := range map[string]map[string]any{
		"empty":                                 {},
		"a header":                              {"X-Mine": "MINE"},
		"our name, theirs":                      {toolsMark: "MY_VAR"},
		"our name, runner-like but other build": {toolsMark: "IAMHERO_TOOLS_MINE"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newToolsRig(t)
			g.cfg.servers["iamhero"][headersKey] = env
			g.look()
			g.look()
			assert.Equal(t, steps("aaaa"), g.cfg.steps())
			assert.Equal(t, env, g.cfg.headers())
			assert.Nil(t, g.cfg.httpHeaders())
			assert.Equal(t, "aaaa", g.r.state.CodexTools)
		})
	}
}

// The user has http_headers: the runner makes env_http_headers instead.
func TestCodexTools_TheOtherTableWhenOneIsTheUsers(t *testing.T) {
	g := newToolsRig(t)
	mine := map[string]any{"X-Mine": "MINE"}
	g.cfg.servers["iamhero"][httpHeadersKey] = mine
	g.look()
	g.look()
	assert.Equal(t, []string{`mcp_servers.iamhero.env_http_headers={"X-Iamhero-Tools":"IAMHERO_TOOLS_aaaa"}`, "reload", "mcp_servers.iamhero.env_http_headers=null"}, g.cfg.steps())
	assert.Equal(t, mine, g.cfg.httpHeaders())
	assert.Nil(t, g.cfg.headers())
}

// Both tables are the user's: the server is left alone and the build stays open, so
// it is done for the same build once the user frees one; a server done already is
// not reloaded again meanwhile.
func TestCodexTools_AServerLeftAloneIsDoneWhenItCanBe(t *testing.T) {
	g := newToolsRig(t)
	g.cfg.servers["iamhero"][headersKey] = map[string]any{}
	g.cfg.servers["iamhero"][httpHeadersKey] = map[string]any{}
	g.cfg.servers["second"] = map[string]any{"url": g.cfg.servers["iamhero"]["url"]}
	g.look()
	g.look()
	assert.Equal(t, []string{`mcp_servers.second.http_headers={"X-Iamhero-Tools":"IAMHERO_TOOLS_aaaa"}`, "reload", "mcp_servers.second.http_headers=null"}, g.cfg.steps())
	assert.Empty(t, g.r.state.CodexTools, "the first still has the old tools")
	g.look()
	assert.Empty(t, g.cfg.steps(), "the second is not reloaded again")
	delete(g.cfg.servers["iamhero"], httpHeadersKey)
	g.look()
	assert.Equal(t, steps("aaaa"), g.cfg.steps())
	assert.Equal(t, "aaaa", g.r.state.CodexTools)
}

// What a killed runner, a lost answer or a version conflict leaves is found by its
// value. A table with nothing but our entry was made by a runner, for the runner
// makes only tables the user does not have: the user's own tables, also empty ones,
// stay as they are.
func TestCodexTools_RecoveryKeepsTheUserTables(t *testing.T) {
	left := map[string]any{toolsMark: toolsVar + "0000"}
	for name, c := range map[string]struct{ http, env, wantHTTP, wantEnv any }{
		"ours in http, the user's empty env": {left, map[string]any{}, nil, map[string]any{}},
		"ours in env, the user's empty http": {map[string]any{}, left, map[string]any{}, nil},
		"ours in http, a key added to it":    {map[string]any{toolsMark: toolsVar + "0000", "X-Mine": "MINE"}, nil, map[string]any{"X-Mine": "MINE"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			g := newToolsRig(t)
			if c.http != nil {
				g.cfg.servers["iamhero"][httpHeadersKey] = c.http
			}
			if c.env != nil {
				g.cfg.servers["iamhero"][headersKey] = c.env
			}
			g.look()
			if c.wantHTTP == nil {
				assert.NotContains(t, g.cfg.servers["iamhero"], httpHeadersKey)
			} else {
				assert.Equal(t, c.wantHTTP, g.cfg.httpHeaders())
			}
			if c.wantEnv == nil {
				assert.NotContains(t, g.cfg.servers["iamhero"], headersKey)
			} else {
				assert.Equal(t, c.wantEnv, g.cfg.headers())
			}
		})
	}
}

// A rollback to the build on record after a build that only some servers got: the
// record was cleared at the first write, so the rollback is done too.
func TestCodexTools_ARollbackAfterAHalfDoneBuild(t *testing.T) {
	g := newToolsRig(t)
	g.look()
	g.look()
	g.cfg.steps()
	g.cfg.servers["iamhero"][headersKey] = map[string]any{}
	g.cfg.servers["iamhero"][httpHeadersKey] = map[string]any{}
	g.cfg.servers["second"] = map[string]any{"url": g.cfg.servers["iamhero"]["url"]}
	g.build = "bbbb"
	g.look()
	g.look()
	assert.Len(t, g.cfg.steps(), 3, "second reads bbbb")
	assert.Empty(t, g.r.state.CodexTools)
	g.build = "aaaa"
	g.look()
	g.look()
	assert.Equal(t, []string{`mcp_servers.second.http_headers={"X-Iamhero-Tools":"IAMHERO_TOOLS_aaaa"}`, "reload", "mcp_servers.second.http_headers=null"}, g.cfg.steps())
}

// The first write was done but its answer was lost: the entry is found by its value
// and goes, and the build is tried again.
func TestCodexTools_TheAnswerOfTheWriteIsLost(t *testing.T) {
	g := newToolsRig(t)
	g.look()
	g.cfg.afterWrite = func(*fakeConfig) {
		g.fc.mu.Lock()
		defer g.fc.mu.Unlock()
		for _, c := range g.fc.conns {
			_ = c.CloseNow()
		}
	}
	g.look()
	assert.Nil(t, g.cfg.httpHeaders())
	assert.Empty(t, g.r.state.CodexTools)
	g.cfg.steps()
	g.r.Codex.tools.next = time.Time{}
	g.look()
	assert.Equal(t, steps("aaaa"), g.cfg.steps())
	assert.Equal(t, "aaaa", g.r.state.CodexTools)
}

// The user makes the table between the read and our write: the write is refused,
// nothing of theirs changes, and the next look takes the other table.
func TestCodexTools_TheUserMakesTheTableFirst(t *testing.T) {
	g := newToolsRig(t)
	mine := map[string]any{"X-Mine": "MINE"}
	g.look()
	g.cfg.beforeWrite = func(c *fakeConfig) {
		c.version++
		c.servers["iamhero"][httpHeadersKey] = mine
	}
	g.look()
	assert.Empty(t, g.cfg.steps())
	assert.Empty(t, g.r.state.CodexTools)
	g.r.Codex.tools.next = time.Time{}
	g.look()
	assert.Equal(t, []string{`mcp_servers.iamhero.env_http_headers={"X-Iamhero-Tools":"IAMHERO_TOOLS_aaaa"}`, "reload", "mcp_servers.iamhero.env_http_headers=null"}, g.cfg.steps())
	assert.Equal(t, mine, g.cfg.httpHeaders())
}

// The user saves an older copy over our entry before the reload: the take-back
// finds nothing of ours, and the build is not taken for done.
func TestCodexTools_OurEntryIsWrittenOver(t *testing.T) {
	g := newToolsRig(t)
	g.look()
	g.cfg.onReload = func(c *fakeConfig) {
		c.onReload = nil
		c.version++
		delete(c.servers["iamhero"], httpHeadersKey)
	}
	g.look()
	assert.Empty(t, g.r.state.CodexTools)
	g.r.Codex.tools.next = time.Time{}
	g.cfg.steps()
	g.look()
	assert.Equal(t, steps("aaaa"), g.cfg.steps())
	assert.Equal(t, "aaaa", g.r.state.CodexTools)
}

// B failed after its reload, then the hub goes back to A: A was done before, but
// threads may have B now, so A is reloaded again.
func TestCodexTools_ARollbackAfterAFailedBuild(t *testing.T) {
	g := newToolsRig(t)
	g.look()
	g.look()
	require.Equal(t, "aaaa", g.r.state.CodexTools)
	g.build = "bbbb"
	g.cfg.onReload = func(c *fakeConfig) {
		c.onReload = nil
		c.version++
		delete(c.servers["iamhero"], httpHeadersKey)
	}
	g.look()
	g.look()
	g.cfg.steps()
	g.build = "aaaa"
	g.look()
	g.r.Codex.tools.next = time.Time{}
	g.look()
	assert.Equal(t, steps("aaaa"), g.cfg.steps())
	assert.Equal(t, "aaaa", g.r.state.CodexTools)
}

// Two servers, the entry of one is written over: the other's entry is found and
// taken back, but the build is not taken for done.
func TestCodexTools_OneOfTwoEntriesIsWrittenOver(t *testing.T) {
	g := newToolsRig(t)
	g.cfg.servers["second"] = map[string]any{"url": g.cfg.servers["iamhero"]["url"]}
	g.look()
	g.cfg.onReload = func(c *fakeConfig) {
		c.onReload = nil
		c.version++
		delete(c.servers["iamhero"], httpHeadersKey)
	}
	g.look()
	assert.Empty(t, g.r.state.CodexTools)
	assert.NotContains(t, g.cfg.servers["second"], httpHeadersKey)
	g.r.Codex.tools.next = time.Time{}
	g.look()
	assert.Equal(t, "aaaa", g.r.state.CodexTools)
}

// A server done for B, left alone through a rollback to A, is reloaded again when
// the hub returns to B: its threads may have A's tools by then.
func TestCodexTools_ACreditOfAnotherBuildIsDropped(t *testing.T) {
	g := newToolsRig(t)
	url := g.cfg.servers["iamhero"]["url"]
	take := func(name string) {
		g.cfg.servers[name] = map[string]any{"url": url, headersKey: map[string]any{}, httpHeadersKey: map[string]any{}}
	}
	free := func(name string) { g.cfg.servers[name] = map[string]any{"url": url} }
	take("second")
	g.build = "bbbb"
	g.look()
	g.look() // iamhero done for bbbb, second left alone
	take("iamhero")
	free("second")
	g.build = "aaaa"
	g.look()
	g.look() // second done for aaaa, iamhero left alone
	free("iamhero")
	g.cfg.steps()
	g.build = "bbbb"
	g.look()
	g.look()
	assert.Contains(t, g.cfg.steps(), `mcp_servers.iamhero.http_headers={"X-Iamhero-Tools":"IAMHERO_TOOLS_bbbb"}`)
	assert.Equal(t, "bbbb", g.r.state.CodexTools)
}
