package vaultfiles

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A link or an open page does not outlive its file, and a file that becomes a
// way out of the vault is not followed.
func TestServe_FileChangesUnderAnOpenSession(t *testing.T) {
	f := newFx(t)
	f.n++
	w := f.get(t, "/f/"+f.token(t, "v1", "img.png", "gone"), "")
	loc := w.Header().Get("Location")
	require.Equal(t, http.StatusOK, f.get(t, loc, "").Code)
	img := filepath.Join(f.root, "img.png")
	require.NoError(t, os.Remove(img))
	assert.Equal(t, http.StatusNotFound, f.get(t, loc, "").Code, "deleted")

	outside := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outside, []byte("outside"), 0o600))
	require.NoError(t, os.Symlink(outside, img))
	got := f.get(t, loc, "")
	assert.Equal(t, http.StatusNotFound, got.Code, "now a link to a file outside")
	assert.NotContains(t, got.Body.String(), "outside")
}

func TestServe_NoToken(t *testing.T) {
	f := newFx(t)
	for _, p := range []string{"/", "/f/", "/v/", "/img.png", "/v/img.png/", "/v/x/img.png"} {
		w := f.get(t, p, "")
		assert.GreaterOrEqual(t, w.Code, 400, p)
		assert.NotEqual(t, "png", w.Body.String(), p)
	}
}
