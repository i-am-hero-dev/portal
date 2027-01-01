//go:build integration

package storage_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/vault"
	"iamhero.dev/internal/vaultfiles"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// The whole chain on real code: a vault is created, files-proxy enrols with
// the code over HTTP, checks in, the hub mints a link, the proxy serves the
// file and reports the use, which lands in the audit log.
func TestEndToEnd_EnrolBeatMintOpenAudit(t *testing.T) {
	st := newStore(t)
	keys, err := vault.ParseKeyring("k1:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	require.NoError(t, err)
	var entries []*auditmodel.Audit
	aud := auditmocks.NewService(t)
	aud.EXPECT().Insert(mock.Anything, mock.Anything).
		Run(func(_ context.Context, a *auditmodel.Audit) { entries = append(entries, a) }).Return()
	svc := vault.New(st, keys, aud)

	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	vault.NewHandler(svc).RegisterPublicRoutes(app)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = app.Shutdown() })
	hubURL := "http://" + ln.Addr().String()

	owner := tenant.Set(context.Background(), "tA")
	_, code, err := svc.Create(owner, "notes")
	require.NoError(t, err)

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "brief.md"), []byte("# brief"), 0o600))
	statePath := filepath.Join(t.TempDir(), "state.json")
	stt, err := vaultfiles.Enroll(context.Background(), hubURL, code, statePath)
	require.NoError(t, err)
	_, err = vaultfiles.Enroll(context.Background(), hubURL, code, statePath)
	require.ErrorContains(t, err, "404", "the code works once")
	info, err := os.Stat(statePath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	_, err = svc.Mint(owner, "vault:notes/brief.md", "HERO-1", "u1")
	require.ErrorContains(t, err, "never come online", "before the first heartbeat")

	cfg := vaultfiles.Config{Root: root, Listen: "127.0.0.1:0", PublicURL: "https://files.test", HubURL: hubURL, StateFile: statePath}
	p, err := vaultfiles.New(cfg, stt, "test", zap.NewNop())
	require.NoError(t, err)
	require.True(t, p.CheckIn(context.Background()), "heartbeat gets the keys")

	link, err := svc.Mint(owner, "vault:notes/brief.md", "HERO-1", "u1")
	require.NoError(t, err)
	u, err := url.Parse(link.URL)
	require.NoError(t, err)
	require.Equal(t, "files.test", u.Host)

	h := p.Handler()
	req := httptest.NewRequest(http.MethodGet, u.EscapedPath(), nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusFound, w.Code, w.Body.String())
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, w.Header().Get("Location"), nil))
	require.Equal(t, http.StatusOK, w2.Code)
	assert.Equal(t, "# brief", w2.Body.String(), "agent (no Accept) gets the raw file")

	require.True(t, p.CheckIn(context.Background()), "second beat sends the use")
	actions := make([]string, 0, len(entries))
	for _, e := range entries {
		actions = append(actions, string(e.ObjectAction))
	}
	assert.Equal(t, "mint,open", strings.Join(actions, ","))
}
