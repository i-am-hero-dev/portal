package sessionrelay

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

// toolsRig is a relay with one open thread and a hub of build aaaa.
type toolsRig struct {
	r     *Relay
	fc    *fakeCodex
	cfg   *fakeConfig
	build string
	now   time.Time
}

func newToolsRig(t *testing.T) *toolsRig {
	t.Helper()
	fc, sock := newFakeCodex(t, map[string]string{"t1": "idle"})
	hub := newFakeHub(t, nil)
	g := &toolsRig{fc: fc, build: "aaaa", now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	hub.build = func() string { return g.build }
	g.cfg = &fakeConfig{servers: map[string]map[string]any{
		"iamhero": {"url": hub.srv.URL + "/mcp"}, "other": {"url": "https://mcp.example.com"},
	}}
	fc.config = g.cfg
	g.r = codexRelay(t, hub, sock, true)
	g.r.StatePath = filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, g.r.Once(context.Background()))
	g.r.Codex.tools.next = time.Time{} // the test looks by its own clock
	return g
}

// look is one look at the hub, a minute after the last one.
func (g *toolsRig) look() {
	g.now = g.now.Add(toolsLookEvery)
	g.r.Codex.readToolsAgain(context.Background(), g.r, g.now)
	g.r.Codex.tools.looks.Wait()
}

func steps(build string) []string {
	return []string{
		`mcp_servers.iamhero.http_headers={"X-Iamhero-Tools":"IAMHERO_TOOLS_` + build + `"}`, "reload",
		"mcp_servers.iamhero.http_headers=null",
	}
}

func TestCodexTools_ANewBuildIsReadByOpenThreads(t *testing.T) {
	g := newToolsRig(t)
	g.look()
	assert.Empty(t, g.cfg.steps(), "one look is not enough")
	g.look()
	assert.Equal(t, steps("aaaa"), g.cfg.steps(), "threads from before this runner may have older tools")
	g.look()
	assert.Empty(t, g.cfg.steps(), "once for a build")
	g.build = "bbbb"
	g.look()
	g.look()
	assert.Equal(t, steps("bbbb"), g.cfg.steps())
	assert.Nil(t, g.cfg.headers())
	g.r.Codex.readToolsAgain(context.Background(), g.r, g.now.Add(time.Second))
	assert.Equal(t, g.now.Add(toolsLookEvery), g.r.Codex.tools.next, "the hub is asked once a minute")
}

func TestCodexTools_WaitsForTheDeployToEnd(t *testing.T) {
	g := newToolsRig(t)
	for _, b := range []string{"aaaa", "bbbb", "aaaa", "bbbb"} {
		g.build = b
		g.look()
	}
	assert.Empty(t, g.cfg.steps())
	g.look()
	assert.Equal(t, steps("bbbb"), g.cfg.steps())
	for _, b := range []string{"unknown", ""} {
		g.build = b
		g.look()
		g.look()
	}
	assert.Empty(t, g.cfg.steps(), "a build without a commit says nothing")
}

func TestCodexTools_ARefusedReloadIsTriedAgain(t *testing.T) {
	g := newToolsRig(t)
	g.fc.refuse["config/mcpServer/reload"] = true
	g.look()
	g.look()
	assert.Nil(t, g.cfg.headers(), "taken back all the same")
	assert.Len(t, g.cfg.steps(), 2)
	for _, pause := range []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour} {
		g.now = g.r.Codex.tools.next.Add(-toolsLookEvery)
		g.look()
		assert.Equal(t, g.now.Add(pause), g.r.Codex.tools.next, "tried less and less often")
	}
	g.fc.refuse["config/mcpServer/reload"] = false
	g.cfg.steps()
	g.now = g.r.Codex.tools.next
	g.look()
	assert.Equal(t, steps("aaaa"), g.cfg.steps())
}

func TestCodexTools_AnEntryLeftBehindGoes(t *testing.T) {
	g := newToolsRig(t)
	g.look()
	g.look()
	g.cfg.steps()
	g.cfg.servers["iamhero"][headersKey] = map[string]any{toolsMark: "IAMHERO_TOOLS_0000"}
	g.look()
	assert.Nil(t, g.cfg.headers(), "also when the build is known")
	g.cfg.servers["iamhero"][headersKey] = map[string]any{toolsMark: "IAMHERO_TOOLS_0000", "X-Mine": "MINE"}
	g.look()
	assert.Equal(t, map[string]any{"X-Mine": "MINE"}, g.cfg.headers())
}

// Two servers point at the hub and only one has a header of the user's: the other
// keeps no empty table. The hub is away, which does not matter for this.
func TestCodexTools_EachServerIsCleanedByItself(t *testing.T) {
	g := newToolsRig(t)
	left := toolsVar + "0000"
	g.cfg.servers["iamhero"][headersKey] = map[string]any{toolsMark: left, "X-Mine": "MINE"}
	g.cfg.servers["second"] = map[string]any{"url": g.cfg.servers["iamhero"]["url"], headersKey: map[string]any{toolsMark: left}}
	g.r.Hub.HTTP = &http.Client{Transport: noHub{}}
	g.look()
	assert.Equal(t, map[string]any{"X-Mine": "MINE"}, g.cfg.headers())
	assert.NotContains(t, g.cfg.servers["second"], headersKey)
}

func TestCodexTools_AnEditOfTheUserInBetweenStays(t *testing.T) {
	const mark = "IAMHERO_TOOLS_aaaa"
	for name, c := range map[string]struct{ edited, left map[string]any }{
		"one more header":       {map[string]any{toolsMark: mark, "X-Mine": "MINE"}, map[string]any{"X-Mine": "MINE"}},
		"ours replaced":         {map[string]any{toolsMark: "MY_VAR"}, map[string]any{toolsMark: "MY_VAR"}},
		"replaced and one more": {map[string]any{toolsMark: "MY_VAR", "X-Mine": "MINE"}, map[string]any{toolsMark: "MY_VAR", "X-Mine": "MINE"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newToolsRig(t)
			g.cfg.onReload = func(f *fakeConfig) { // the user edits the table the runner made
				f.version++
				f.servers["iamhero"][httpHeadersKey] = c.edited
			}
			for range 4 {
				g.look()
			}
			assert.Equal(t, c.left, g.cfg.httpHeaders())
		})
	}
}

// The runner stops, or the connection breaks, while Codex reloads: the setting is
// taken back all the same, before the relay ends.
func TestCodexTools_StoppedInTheMiddle(t *testing.T) {
	for name, broken := range map[string]bool{"stopped": false, "connection lost": true} {
		t.Run(name, func(t *testing.T) {
			g := newToolsRig(t)
			g.look()
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			g.cfg.onReload = func(*fakeConfig) {
				if broken {
					g.fc.mu.Lock()
					defer g.fc.mu.Unlock()
					for _, c := range g.fc.conns {
						_ = c.CloseNow()
					}
					return
				}
				stop()
				time.Sleep(20 * time.Millisecond) // the call is given up before its answer
			}
			g.r.Codex.readToolsAgain(ctx, g.r, g.now.Add(toolsLookEvery))
			g.r.Codex.tools.looks.Wait()
			assert.Equal(t, steps("aaaa"), g.cfg.steps())
			assert.Empty(t, g.r.state.CodexTools, "not done, the next runner does it")
		})
	}
}

func TestCodexTools_ASlowCodexHoldsUpNoMessage(t *testing.T) {
	g := newToolsRig(t)
	g.look()
	g.fc.hang["config/read"] = true
	ctx, stop := context.WithCancel(context.Background())
	g.r.Codex.readToolsAgain(ctx, g.r, g.now.Add(toolsLookEvery))
	begin := utc.Now()
	require.NoError(t, g.r.Once(ctx))
	assert.Less(t, time.Since(begin), callTimeout/2)
	stop()
	g.r.Codex.tools.looks.Wait()
}

func TestCodexTools_ARestartKeepsTheBuild(t *testing.T) {
	g := newToolsRig(t)
	g.look()
	g.look()
	require.NotEmpty(t, g.cfg.steps())
	g.r.state = relayState{}
	g.r.loadState()
	g.r.Codex.tools.seen = ""
	g.look()
	g.look()
	assert.Empty(t, g.cfg.steps())
}

func TestCodexTools_LeavesOtherSettingsAlone(t *testing.T) {
	for name, change := range map[string]func(*fakeConfig){
		"both tables are the user's": func(c *fakeConfig) {
			c.servers["iamhero"][headersKey] = map[string]any{}
			c.servers["iamhero"][httpHeadersKey] = map[string]any{}
		},
		"another hub":       func(c *fakeConfig) { c.servers["iamhero"]["url"] = "https://hub.example.com/mcp" },
		"not the user file": func(c *fakeConfig) { c.layer = "project" },
	} {
		t.Run(name, func(t *testing.T) {
			g := newToolsRig(t)
			change(g.cfg)
			g.look()
			g.look()
			assert.Empty(t, g.cfg.steps())
		})
	}
}

func TestCodexTools_OnlyWithTheChannelOn(t *testing.T) {
	g := newToolsRig(t)
	flag := g.r.Codex.Flag
	once := func() {
		g.r.Codex.tools.next = time.Time{}
		require.NoError(t, g.r.Once(context.Background()))
		g.r.Codex.tools.looks.Wait()
	}
	g.r.Codex.Flag += "-off"
	once()
	once()
	assert.Empty(t, g.cfg.steps())
	g.r.Codex.Flag = flag
	once()
	once()
	assert.Equal(t, steps("aaaa"), g.cfg.steps(), "the loop of the relay does it")
}
