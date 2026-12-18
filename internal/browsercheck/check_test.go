package browsercheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chromeOrSkip finds a Chrome to drive; the test needs a real browser.
func chromeOrSkip(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("chromium"); err == nil {
		return p
	}
	t.Skip("no Chrome or Chromium here")
	return ""
}

const head = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>t</title></head><body><main>`

func pages() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(head + `<h1>Fine</h1><p>Text with an <a href="/ok">inline link</a>.</p>
<button style="min-height:44px;min-width:44px">Go</button>
<a href="/ok" style="position:relative;display:inline-block;height:18px;font-size:12px">chip<span></span></a>
<style>a[style*="18px"]::after{content:"";position:absolute;inset:-13px}</style></main></body></html>`))
	})
	mux.HandleFunc("/bad", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(head + `<h1>Bad</h1><div style="width:900px">wide</div>
<button style="height:20px;padding:0;font-size:10px">x</button>
<img src="/boom" style="width:10px;height:10px"><script>console.error("kaput")</script></main></body></html>`))
	})
	mux.HandleFunc("/boom", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	return mux
}

func TestRun_FindsProblemsAndPassesCleanPage(t *testing.T) {
	chrome := chromeOrSkip(t)
	srv := httptest.NewServer(pages())
	t.Cleanup(srv.Close)
	out := t.TempDir()

	// axe.min.js is not in the repo: BROWSERCHECK_AXE points at a copy
	// (the image has it at /opt/axe); without it the axe rules are skipped.
	axe := os.Getenv("BROWSERCHECK_AXE")
	res, err := Run(context.Background(), &Config{Base: srv.URL, Pages: []string{"/ok", "/bad", "/missing"}, OutDir: out, Chrome: chrome, Axe: axe})
	require.NoError(t, err)
	require.Len(t, res.Views, 12, "3 pages x 2 widths x 2 themes")
	assert.False(t, res.Pass)

	kinds := map[string]map[string]bool{}
	for _, v := range res.Views {
		key := v.Path
		if kinds[key] == nil {
			kinds[key] = map[string]bool{}
		}
		for _, p := range v.Problems {
			kinds[key][p.Kind] = true
		}
		if v.Path == "/missing" {
			continue
		}
		_, serr := os.Stat(v.Screenshot)
		assert.NoError(t, serr, "screenshot of %s %d %s", v.Path, v.Width, v.Theme)
		if v.Path == "/ok" {
			assert.Empty(t, v.Problems, "%d %s", v.Width, v.Theme)
		}
	}
	for _, k := range []string{"scroll", "target", "console", "http"} {
		assert.True(t, kinds["/bad"][k], "the bad page shows %s", k)
	}
	assert.True(t, kinds["/missing"]["http"], "a 404 page is a finding")
	if axe != "" {
		assert.True(t, kinds["/bad"]["axe"], "axe: the bad image has no alt")
	}
	for _, v := range res.Views {
		if v.Path == "/bad" && v.Width == 390 {
			s := make([]string, 0, len(v.Problems))
			for _, p := range v.Problems {
				s = append(s, p.Kind+": "+p.Detail)
			}
			t.Log(strings.Join(s, "\n"))
			break
		}
	}
}

func TestConfig_Refuses(t *testing.T) {
	for _, c := range []Config{
		{Base: "file:///etc", OutDir: t.TempDir()},
		{Base: "http://a", Pages: []string{"x"}, OutDir: t.TempDir()},
		{Base: "http://a", Themes: []string{"blue"}, OutDir: t.TempDir()},
	} {
		assert.Error(t, c.defaults())
	}
}

func TestHostRules_OnlyTheAppResolves(t *testing.T) {
	require.Equal(t, "MAP * ~NOTFOUND , EXCLUDE hub", hostRules("http://hub:3000"))
	require.Equal(t, "MAP * ~NOTFOUND , EXCLUDE 172.20.0.3", hostRules("http://172.20.0.3:3000/"))
}
