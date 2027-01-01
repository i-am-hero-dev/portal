package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/github/mocks"
)

// bindings are the tenants that each installation is bound to.
type bindings map[int64][]string

// bound is the check of the installations against what by says at the time of the call.
func bound(t testing.TB, by bindings) *mocks.Installations {
	inst := mocks.NewInstallations(t)
	inst.EXPECT().MayUse(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, id int64, _ string, use *ghinstall.Use) error {
			if !slices.Contains(by[id], use.TenantID) {
				return ghinstall.ErrNotBound
			}
			return nil
		}).Maybe()
	return inst
}

// appKey is made once: every test needs one, and it takes a good part of a second.
var appKey = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) })

func testKey(t *testing.T) (string, *rsa.PrivateKey) {
	t.Helper()
	key, err := appKey()
	require.NoError(t, err)
	p := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return base64.StdEncoding.EncodeToString(p), key
}

// fakeGitHub: acme/portal is installation 42; other repos 404.
func fakeGitHub(t *testing.T, key *rsa.PrivateKey, asked *map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/repos/acme/portal/installation":
			tok, err := jwt.Parse(strings.TrimPrefix(auth, "Bearer "), func(*jwt.Token) (any, error) { return &key.PublicKey, nil })
			require.NoError(t, err, "a valid App JWT")
			iss, _ := tok.Claims.GetIssuer()
			require.Equal(t, "123", iss)
			_, _ = w.Write([]byte(`{"id":42}`))
		case r.URL.Path == "/app/installations/42/access_tokens":
			require.NoError(t, json.NewDecoder(r.Body).Decode(asked))
			_, _ = w.Write([]byte(`{"token":"ghs_x","expires_at":"2026-11-30T03:00:00Z"}`))
		case r.URL.Path == "/repos/acme/portal/pulls" && r.Method == http.MethodPost:
			require.Equal(t, "token ghs_x", auth)
			_, _ = w.Write([]byte(`{"number":9,"html_url":"https://github.com/acme/portal/pull/9"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
}

func TestAppClient_RepoTokenOnlyForTheBoundTenantAndOneRepo(t *testing.T) {
	b64, key := testKey(t)
	var asked map[string]any
	srv := fakeGitHub(t, key, &asked)
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	ctx := context.Background()

	tok, _, err := c.RepoToken(ctx, &ghinstall.Use{TenantID: "alice"}, "acme", "portal")
	require.NoError(t, err)
	require.Equal(t, "ghs_x", tok)
	require.Equal(t, []any{"portal"}, asked["repositories"], "the token is for that repo only")
	require.Equal(t, map[string]any{"contents": "write", "pull_requests": "write"}, asked["permissions"])

	_, _, err = c.RepoToken(ctx, &ghinstall.Use{TenantID: "bob"}, "acme", "portal")
	require.ErrorIs(t, err, ErrAppNoAccess, "an installation bound to another tenant gives nothing")
	_, _, err = c.RepoToken(ctx, &ghinstall.Use{TenantID: "alice"}, "acme", "other")
	require.ErrorIs(t, err, ErrAppNoAccess, "not installed")
	_, _, err = c.RepoToken(ctx, &ghinstall.Use{TenantID: "alice"}, "acme/../x", "y")
	require.Error(t, err)

	pr, err := c.OpenPR(ctx, tok, "acme", "portal", "hero/HERO-1", "main", "t", "b")
	require.NoError(t, err)
	require.Equal(t, 9, pr.Number)
}

// A mirror fetch token can only read the repo (HERO-213).
func TestAppClient_ReadTokenOnlyReads(t *testing.T) {
	b64, key := testKey(t)
	var asked map[string]any
	srv := fakeGitHub(t, key, &asked)
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL

	tok, _, err := c.ReadToken(context.Background(), &ghinstall.Use{TenantID: "alice"}, "acme", "portal")
	require.NoError(t, err)
	require.Equal(t, "ghs_x", tok)
	require.Equal(t, []any{"portal"}, asked["repositories"])
	require.Equal(t, map[string]any{"contents": "read"}, asked["permissions"])
	_, _, err = c.ReadToken(context.Background(), &ghinstall.Use{TenantID: "bob"}, "acme", "portal")
	require.ErrorIs(t, err, ErrAppNoAccess, "bound to another tenant")
}
