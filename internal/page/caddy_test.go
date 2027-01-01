package page

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readCaddyTemplate returns the deploy's Caddy template. The deploy files are
// not part of the open-source tree, so there the comparison has nothing to
// compare against and the test is skipped rather than failed.
func readCaddyTemplate(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../ansible/templates/caddy-iamhero.caddy.j2")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no ansible/ in this tree (open-source export)")
	}
	require.NoError(t, err)
	return raw
}

// noTransform is added to the hub's Cache-Control once the answer is compressed.
const noTransform = "\t\t>Cache-Control \"^(.*)$\" \"$1, no-transform\"\n"

// TestCaddyPolicyMatchesGo keeps the two copies of the policy in step: Caddy
// sets it on every response of the pages site, the hub sets it on page
// answers. If they drift, one layer weakens the other without anyone seeing.
func TestCaddyPolicyMatchesGo(t *testing.T) {
	raw := readCaddyTemplate(t)
	site := string(raw)
	i := strings.Index(site, "{{ pages_domain }} {")
	require.GreaterOrEqual(t, i, 0, "the pages site block exists")
	hub, rest := site[:i], site[i:]
	// Without the public site: a rule that is only there must not count here.
	site, public, found := strings.Cut(rest, "{% if public_pages_domain %}")
	require.True(t, found, "the public site follows")

	m := regexp.MustCompile(`\?Content-Security-Policy "([^"]+)"`).FindStringSubmatch(site)
	require.Len(t, m, 2, "the pages site sets the policy")
	got := strings.NewReplacer("{{ domain }}", "iamhero.dev", "{{ pages_base_url }}", "https://iamhero.page").Replace(m[1])
	assert.Equal(t, Policy("https://iamhero.dev", "https://iamhero.page"), got)

	assert.Contains(t, site, "-Set-Cookie\n\t\tdefer", "Set-Cookie is stripped after the proxy answered")
	assert.Contains(t, site, noTransform, "Cloudflare adds no script to a page")
	assert.NotContains(t, hub, "no-transform\"", "only the pages site gets it")
	assert.NotContains(t, public, "no-transform", "only the pages site gets it")
	assert.NotContains(t, site, ">-Set-Cookie", "the > prefix does not delete, it adds a header named -Set-Cookie")
	assert.NotContains(t, site, "import sec_headers", "its X-Frame-Options would block the hub's frame")
	assert.Contains(t, site, "@pages path / /q/* /p/*")
	assert.Contains(t, site, `respond "not found" 404`, "everything else is 404")
}

// TestCaddyPublicSiteMatchesGo does the same for the public pages site: its
// own domain, only /p/*, the same policy as the Go side with its own origin
// (frame-ancestors names the hub and itself, never the task pages site).
func TestCaddyPublicSiteMatchesGo(t *testing.T) {
	raw := readCaddyTemplate(t)
	all := string(raw)
	i := strings.Index(all, "{{ public_pages_domain }} {")
	require.GreaterOrEqual(t, i, 0, "the public pages site block exists")
	site := all[i:]

	m := regexp.MustCompile(`\?Content-Security-Policy "([^"]+)"`).FindStringSubmatch(site)
	require.Len(t, m, 2, "the public site sets the policy")
	got := strings.NewReplacer("{{ domain }}", "iamhero.dev", "{{ public_pages_base_url }}", "https://iamhero.link").Replace(m[1])
	assert.Equal(t, Policy("https://iamhero.dev", "https://iamhero.link"), got)

	assert.Contains(t, site, "-Set-Cookie\n\t\tdefer", "Set-Cookie is stripped after the proxy answered")
	assert.NotContains(t, site, "import sec_headers", "no hub headers on agent HTML")
	assert.Contains(t, site, "@pages path / /p/*\n")
	assert.NotContains(t, site, "/q/*", "task pages are not reachable on the public site")
	assert.Contains(t, site, `respond "not found" 404`, "everything else is 404")
	j := strings.Index(all, "{% if public_pages_domain %}")
	require.GreaterOrEqual(t, j, 0)
	assert.Less(t, j, i, "the block is inside the condition: off unless a domain is set")
}
