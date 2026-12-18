package vault

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/audit"
	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
	"iamhero.dev/pkg/vaultlink"
)

// testSession(t) is the package's database on the shared Mongo container; a
// test that calls it is skipped without Docker.
func testSession(t testing.TB) *mg.Session {
	t.Helper()
	return dockermongo.SharedSession(t, "test_vault")
}

// TestMain removes the shared Mongo container if a test started one
// (HERO-291: Mongo starts on first use, so unit tests run without Docker).
func TestMain(m *testing.M) {
	code := m.Run()
	dockermongo.StopShared()
	os.Exit(code)
}

const testKeys = "k2:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=,k1:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

func newService(t *testing.T) *Service {
	t.Helper()
	coll := testSession(t).Collection("vaults_" + strings.ReplaceAll(t.Name(), "/", "_"))
	st := NewStore(coll)
	require.NoError(t, st.EnsureIndexes(context.Background()))
	keys, err := ParseKeyring(testKeys)
	require.NoError(t, err)
	return New(st, keys, audit.NewNoOpService())
}

// online creates a vault in tenant, enrols it and sends one heartbeat.
func online(t *testing.T, s *Service, tenantID, name string) (string, *Enrolled) {
	t.Helper()
	ctx := tenant.Set(context.Background(), tenantID)
	_, code, err := s.Create(ctx, name)
	require.NoError(t, err)
	en, err := s.Enroll(context.Background(), code)
	require.NoError(t, err)
	_, err = s.Heartbeat(context.Background(), en.Token, BeatIn{BaseURL: "https://files." + name + ".test/", Healthy: true})
	require.NoError(t, err)
	return code, en
}

func pubKeys(t *testing.T, s *Service) map[string]ed25519.PublicKey {
	t.Helper()
	out := map[string]ed25519.PublicKey{}
	for kid, b := range s.keys.Public() {
		raw, err := base64.StdEncoding.DecodeString(b)
		require.NoError(t, err)
		out[kid] = raw
	}
	return out
}

func TestMint_VerifiesAtTheVaultsProxyOnly(t *testing.T) {
	s := newService(t)
	_, a := online(t, s, "tA", "notes")
	_, b := online(t, s, "tB", "studio")
	ctxA := tenant.Set(context.Background(), "tA")

	link, err := s.Mint(ctxA, "vault:notes/проєкти/my note.md", "HERO-1", "u1")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(link.URL, "https://files.notes.test/f/"), link.URL)
	tok, err := url.PathUnescape(strings.TrimPrefix(link.URL, "https://files.notes.test/f/"))
	require.NoError(t, err)

	c, err := vaultlink.Verify(tok, pubKeys(t, s), a.VaultID, utc.Now())
	require.NoError(t, err)
	assert.Equal(t, "k2", c.Kid, "first key signs")
	assert.Equal(t, "проєкти/my note.md", c.Path)
	assert.Equal(t, "HERO-1", c.Task)

	_, err = vaultlink.Verify(tok, pubKeys(t, s), b.VaultID, utc.Now())
	require.ErrorIs(t, err, vaultlink.ErrAudience, "another user's proxy refuses it")
}

func TestMint_OtherTenantsVaultIsNotFound(t *testing.T) {
	s := newService(t)
	online(t, s, "tA", "notes")
	_, err := s.Mint(tenant.Set(context.Background(), "tB"), "vault:notes/a.md", "X-1", "u2")
	require.True(t, kindOf(err) == errx.KindNotFound, "got %v", err)
}

func TestMint_RefusesOfflineDisabledAndBadPaths(t *testing.T) {
	s := newService(t)
	ctx := tenant.Set(context.Background(), "tA")
	_, _, err := s.Create(ctx, "never")
	require.NoError(t, err)
	_, err = s.Mint(ctx, "vault:never/a.md", "X-1", "u")
	require.ErrorContains(t, err, "never come online")

	online(t, s, "tA", "old")
	v, err := s.store.ByName(ctx, "old")
	require.NoError(t, err)
	require.NoError(t, s.store.SaveBeat(ctx, v.ID, "https://x.test", Heartbeat{At: utc.Now().Add(-12 * OnlineWindow)}))
	_, err = s.Mint(ctx, "vault:old/a.md", "X-1", "u")
	require.ErrorContains(t, err, "vault old is offline, last seen 36 min ago")

	online(t, s, "tA", "off")
	require.NoError(t, s.SetDisabled(ctx, "off", true))
	_, err = s.Mint(ctx, "vault:off/a.md", "X-1", "u")
	require.ErrorContains(t, err, "disabled")

	for _, ref := range []string{"notes/a.md", "vault:off", "vault:off/../x", "vault:off//etc/passwd", "vault:off/.env", "vault:../a"} {
		_, err = s.Mint(ctx, ref, "X-1", "u")
		require.True(t, kindOf(err) == errx.KindValidation, "%s: %v", ref, err)
	}
}

func TestEnroll_CodeWorksOnceAndReEnrolReplacesToken(t *testing.T) {
	s := newService(t)
	code, first := online(t, s, "tA", "notes")
	_, err := s.Enroll(context.Background(), code)
	require.Error(t, err, "code is single use")

	ctx := tenant.Set(context.Background(), "tA")
	code2, err := s.NewEnrollCode(ctx, "notes")
	require.NoError(t, err)
	second, err := s.Enroll(context.Background(), code2)
	require.NoError(t, err)
	assert.Equal(t, first.VaultID, second.VaultID)

	_, err = s.Heartbeat(context.Background(), first.Token, BeatIn{BaseURL: "https://x.test"})
	require.True(t, kindOf(err) == errx.KindUnauthorized, "old token stops working: %v", err)
	_, err = s.Heartbeat(context.Background(), second.Token, BeatIn{BaseURL: "https://x.test"})
	require.NoError(t, err)
}

func TestEnroll_ExpiredCode(t *testing.T) {
	s := newService(t)
	ctx := tenant.Set(context.Background(), "tA")
	v, _, err := s.Create(ctx, "notes")
	require.NoError(t, err)
	require.NoError(t, s.store.SetEnrollCode(ctx, v.ID, hashSecret("CODE"), utc.Now().Add(-1)))
	_, err = s.Enroll(context.Background(), "CODE")
	require.True(t, kindOf(err) == errx.KindNotFound)
}

func TestHeartbeat_UpdatesStatusAndReturnsKeys(t *testing.T) {
	s := newService(t)
	_, en := online(t, s, "tA", "notes")
	out, err := s.Heartbeat(context.Background(), en.Token, BeatIn{BaseURL: "https://files.notes.test", Version: "v1", Healthy: true, Files: 295})
	require.NoError(t, err)
	assert.Len(t, out.Keys, 2, "active and previous key")
	assert.Equal(t, "notes", out.Name)
	v, err := s.store.ByName(tenant.Set(context.Background(), "tA"), "notes")
	require.NoError(t, err)
	assert.True(t, v.Online(utc.Now()))
	assert.Equal(t, 295, v.Beat.Files)

	_, err = s.Heartbeat(context.Background(), en.Token, BeatIn{BaseURL: "http://f.test"})
	require.True(t, kindOf(err) == errx.KindValidation, "plain http base URL refused")
	_, err = s.Heartbeat(context.Background(), "ihr_agenttoken", BeatIn{BaseURL: "https://f.test"})
	require.True(t, kindOf(err) == errx.KindUnauthorized, "an API token is not a source token")
}

func TestCreate_NameRulesAndUniquePerTenant(t *testing.T) {
	s := newService(t)
	ctxA := tenant.Set(context.Background(), "tA")
	_, _, err := s.Create(ctxA, "bad name")
	require.True(t, kindOf(err) == errx.KindValidation)
	_, _, err = s.Create(ctxA, "notes")
	require.NoError(t, err)
	_, _, err = s.Create(ctxA, "notes")
	require.True(t, kindOf(err) == errx.KindConflict)
	_, _, err = s.Create(tenant.Set(context.Background(), "tB"), "notes")
	require.NoError(t, err, "same name in another tenant is fine")
	list, err := s.List(ctxA)
	require.NoError(t, err)
	require.Len(t, list, 1)
}

func TestParseKeyring(t *testing.T) {
	k, err := ParseKeyring("")
	require.NoError(t, err)
	assert.Nil(t, k)
	for _, bad := range []string{"k1", "k1:notb64!", "k1:AAAA", ":AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", testKeys + ",k1:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="} {
		_, err := ParseKeyring(bad)
		require.Error(t, err, bad)
	}
}

func kindOf(err error) errx.Kind {
	var e *errx.Error
	if errors.As(err, &e) {
		return e.Kind()
	}
	return -1
}

func TestMint_RefusedForAreaLimitedCallers(t *testing.T) {
	s := newService(t)
	online(t, s, "tA", "notes")
	ctx := areascope.With(tenant.Set(context.Background(), "tA"), &areascope.Scope{Areas: []string{"Work"}})
	_, err := s.Mint(ctx, "vault:notes/a.md", "X-1", "u")
	require.Equal(t, errx.KindForbidden, kindOf(err), "got %v", err)
}

func TestHeartbeat_BaseURLPinnedUntilReEnrol(t *testing.T) {
	s := newService(t)
	_, en := online(t, s, "tA", "notes") // pinned to https://files.notes.test
	_, err := s.Heartbeat(context.Background(), en.Token, BeatIn{BaseURL: "https://evil.example"})
	require.Equal(t, errx.KindConflict, kindOf(err), "a stolen token cannot move the links")
	_, err = s.Heartbeat(context.Background(), en.Token, BeatIn{BaseURL: "https://files.notes.test/"})
	require.NoError(t, err, "same URL, trailing slash ignored")

	code, err := s.NewEnrollCode(tenant.Set(context.Background(), "tA"), "notes")
	require.NoError(t, err)
	en2, err := s.Enroll(context.Background(), code)
	require.NoError(t, err)
	_, err = s.Heartbeat(context.Background(), en2.Token, BeatIn{BaseURL: "https://files.moved.example"})
	require.NoError(t, err, "after re-enroll the next heartbeat pins the new URL")
}

func TestCheckBaseURL(t *testing.T) {
	for _, bad := range []string{
		"http://f.example.com", "https://user:pw@f.example.com", "https://10.0.0.1", "https://[::1]",
		"https://localhost", "https://nas.local", "https://f.example.com/?x=1", "https://f.example.com/#a", "https://intranet", "https://x.internal",
	} {
		_, err := checkBaseURL(bad)
		assert.Error(t, err, bad)
	}
	got, err := checkBaseURL("https://files.example.com:8443/proxy/")
	require.NoError(t, err)
	assert.Equal(t, "https://files.example.com:8443/proxy", got)
}

type countAudit struct {
	mu sync.Mutex
	n  int
	// tenants is the tenant of each entry's context (HERO-362).
	tenants []string
}

func (c *countAudit) Insert(ctx context.Context, _ *auditmodel.Audit) {
	c.mu.Lock()
	c.n++
	c.tenants = append(c.tenants, tenant.Get(ctx))
	c.mu.Unlock()
}

func TestReportUsage_ThrottledAndDeduped(t *testing.T) {
	s := newService(t)
	aud := &countAudit{}
	s.audit = aud
	_, en := online(t, s, "tA", "notes")
	uses := []Use{{JTI: "j1", Status: 302, Path: strings.Repeat("p", 5000)}, {JTI: "j2", Status: 410}}
	require.NoError(t, s.ReportUsage(context.Background(), en.Token, uses))
	assert.Equal(t, 2, aud.n)
	require.Len(t, aud.tenants, 2)
	assert.Equal(t, "tA", aud.tenants[0], "the entry is written in the vault's tenant")
	err := s.ReportUsage(context.Background(), en.Token, uses)
	require.Equal(t, errx.KindConflict, kindOf(err), "second report within 10 s")
	s.usage.last = map[string]time.Time{} // as if 10 s passed
	require.NoError(t, s.ReportUsage(context.Background(), en.Token, uses))
	assert.Equal(t, 2, aud.n, "a resent batch is not recorded twice")
	require.Error(t, s.ReportUsage(context.Background(), "ihr_x", nil))
	require.Error(t, s.ReportUsage(context.Background(), en.Token, make([]Use, 501)))
}
