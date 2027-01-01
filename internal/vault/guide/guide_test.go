package guide

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

func TestDownloads_OnlyReleaseFiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "files-proxy-linux-amd64"), []byte("bin"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte("sum"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("no"), 0o600))
	app := fiber.New()
	New(dir).RegisterPublicRoutes(app)
	get := func(name string) int {
		resp, err := app.Test(httptest.NewRequest("GET", "/downloads/files-proxy/"+name, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		return resp.StatusCode
	}
	assert.Equal(t, 200, get("files-proxy-linux-amd64"))
	assert.Equal(t, 200, get("SHA256SUMS"))
	assert.Equal(t, 404, get("files-proxy-darwin-arm64"), "listed name, file not built")
	assert.Equal(t, 404, get("secret.txt"))
	assert.Equal(t, 404, get("..%2Fsecret.txt"))
}

func TestGuide_CoversTheDeliverables(t *testing.T) {
	page := New(t.TempDir()).page
	for _, want := range []string{"systemd", "launchd", "docker", "Cloudflare Tunnel", "Caddy", "Disable", ".env", "SHA256SUMS", "UPDATE", "push-grant", "push enroll", "--include"} {
		assert.True(t, strings.Contains(page, want), want)
	}
	assert.NotContains(t, page, "<script")
}
