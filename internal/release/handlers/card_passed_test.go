package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/release"
)

func TestCard_PassedOver(t *testing.T) {
	r, path := newRig("chore: tidy")
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, `t-kv-l">passed over`)

	c := &r.st.Line.Commits[0]
	r.st.Answer.PassedOver = &release.PassedOver{Commit: c, By: &release.Block{Commit: c}, AcceptedAt: c, Detail: "the ok <b>came</b> later"}
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, `t-kv-l">passed over`)
	assert.Contains(t, html, `id="release-passed-aaaaaaaa-0"`)
	assert.Contains(t, html, "the ok &lt;b&gt;came&lt;/b&gt; later")
	assert.Contains(t, html, "Ship a newer commit that has aaaaaaaa, once one may ship.")
}
