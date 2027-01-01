package api

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/auth/views"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type fakeSources struct{ disabled map[string]bool }

func (f *fakeSources) VaultRows(context.Context) ([]views.VaultRow, error) {
	return []views.VaultRow{{Name: "notes", State: "online"}}, nil
}

func (f *fakeSources) Create(_ context.Context, name string) (string, error) {
	if name == "notes" {
		return "", errx.Conflict(`vault "notes" already exists`)
	}
	return "CODE1", nil
}
func (f *fakeSources) NewCode(context.Context, string) (string, error) { return "CODE2", nil }
func (f *fakeSources) SetDisabled(_ context.Context, name string, d bool) error {
	f.disabled[name] = d
	return nil
}
func (f *fakeSources) HubURL() string { return "https://iamhero.dev" }

func TestVaultRoutes(t *testing.T) {
	h := &ViewHandler{}
	src := &fakeSources{disabled: map[string]bool{}}
	h.SetVaults(src)
	app := fiber.New()
	h.registerVaultRoutes(app)
	post := func(path, body string) (int, string) {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(b)
	}
	code, out := post("/profile/vaults", "name=studio")
	assert.Equal(t, 200, code)
	assert.Contains(t, out, "files-proxy enroll CODE1 --hub https://iamhero.dev")

	code, out = post("/profile/vaults", "name=notes")
	assert.Equal(t, 200, code, "htmx swaps the panel with its error line")
	assert.Contains(t, out, "already exists")

	_, out = post("/profile/vaults/notes/code", "")
	assert.Contains(t, out, "CODE2")
	_, _ = post("/profile/vaults/notes/disable", "")
	assert.True(t, src.disabled["notes"])
}
