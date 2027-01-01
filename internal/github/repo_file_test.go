package github

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/repofile"
)

func TestRepoFiles_ReadAt(t *testing.T) {
	b64, key := testKey(t)
	base := fakeGitHub(t, key, &map[string]any{})
	t.Cleanup(base.Close)
	const blob = "cccccccccccccccccccccccccccccccccccccccc"
	big := strings.Repeat("x", 1<<20+7)
	file := func(content, encoding string, size int) string {
		return fmt.Sprintf(`{"type":"file","encoding":%q,"content":%q,"sha":%q,"size":%d}`, encoding, content, blob, size)
	}
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	answers := map[string]string{
		"/repos/acme/portal/commits/aaaaaaa":        `{"sha":"` + tierMainSHA + `"}`,
		"/repos/acme/portal/commits/deadbeef":       `{"sha":"` + tierMainSHA + `"}`, // a branch of that name
		"/repos/acme/portal/contents/docs/a%20b.md": file(enc("# hi"), "base64", 4),
		"/repos/acme/portal/contents/big.txt":       file("", "none", len(big)),
		"/repos/acme/portal/git/blobs/" + blob:      file(enc(big), "base64", len(big)),
		"/repos/acme/portal/contents/huge.bin":      file("", "none", repofile.MaxSize+1),
		"/repos/acme/portal/contents/docs":          `[{"type":"file"}]`,
		"/repos/acme/portal/contents/module":        `{"type":"submodule","sha":"` + blob + `"}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/commits/ccccccc") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/over100mb.bin") {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errors":[{"code":"too_large"}]}`))
			return
		}
		if a, ok := answers[r.URL.EscapedPath()]; ok {
			if strings.Contains(r.URL.Path, "/contents/") {
				assert.Equal(t, tierMainSHA, r.URL.Query().Get("ref"))
			}
			_, _ = w.Write([]byte(a))
			return
		}
		base.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	read := func(tenant, sha, path string) (*repofile.Read, error) {
		return RepoFiles{App: c}.ReadAt(context.Background(), &ghinstall.Use{TenantID: tenant}, "acme/portal", sha, path)
	}

	got, err := read("alice", "aaaaaaa", "docs/a b.md")
	require.NoError(t, err)
	assert.Equal(t, &repofile.Read{SHA: tierMainSHA, Blob: blob, Data: []byte("# hi")}, got)
	got, err = read("alice", tierMainSHA, "big.txt")
	require.NoError(t, err)
	assert.Len(t, got.Data, len(big), "over 1 MB it comes from the blob")

	for name, ask := range map[string][3]string{
		"missing file":          {"alice", tierMainSHA, "gone.md"},
		"no permission":         {"alice", "ccccccc", "a.md"},
		"folder":                {"alice", tierMainSHA, "docs"},
		"submodule":             {"alice", tierMainSHA, "module"},
		"too big":               {"alice", tierMainSHA, "huge.bin"},
		"over 100 MB":           {"alice", tierMainSHA, "over100mb.bin"},
		"no such commit":        {"alice", "bbbbbbb", "a.md"},
		"branch like a commit":  {"alice", "deadbeef", "a.md"},
		"App of another tenant": {"mallory", tierMainSHA, "docs/a b.md"},
	} {
		_, err := read(ask[0], ask[1], ask[2])
		var no *repofile.Refusal
		require.ErrorAs(t, err, &no, name)
	}
}
