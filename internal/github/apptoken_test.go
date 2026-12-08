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
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

type bound map[int64][]string

func (b bound) Tenants(_ context.Context, id int64) ([]string, error) { return b[id], nil }

func testKey(t *testing.T) (string, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	p := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return base64.StdEncoding.EncodeToString(p), key
}

// fakeGitHub: tggo/iamhero.dev is installation 42; other repos 404.
func fakeGitHub(t *testing.T, key *rsa.PrivateKey, asked *map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/repos/tggo/iamhero.dev/installation":
			tok, err := jwt.Parse(strings.TrimPrefix(auth, "Bearer "), func(*jwt.Token) (any, error) { return &key.PublicKey, nil })
			require.NoError(t, err, "a valid App JWT")
			iss, _ := tok.Claims.GetIssuer()
			require.Equal(t, "123", iss)
			_, _ = w.Write([]byte(`{"id":42}`))
		case r.URL.Path == "/app/installations/42/access_tokens":
			require.NoError(t, json.NewDecoder(r.Body).Decode(asked))
			_, _ = w.Write([]byte(`{"token":"ghs_x","expires_at":"2026-11-30T03:00:00Z"}`))
		case r.URL.Path == "/repos/tggo/iamhero.dev/pulls" && r.Method == http.MethodPost:
			require.Equal(t, "token ghs_x", auth)
			_, _ = w.Write([]byte(`{"number":9,"html_url":"https://github.com/tggo/iamhero.dev/pull/9"}`))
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
	c, err := NewAppClient("123", b64, bound{42: {"alice"}})
	require.NoError(t, err)
	c.APIURL = srv.URL
	ctx := context.Background()

	tok, _, err := c.RepoToken(ctx, "alice", "tggo", "iamhero.dev")
	require.NoError(t, err)
	require.Equal(t, "ghs_x", tok)
	require.Equal(t, []any{"iamhero.dev"}, asked["repositories"], "the token is for that repo only")
	require.Equal(t, map[string]any{"contents": "write", "pull_requests": "write"}, asked["permissions"])

	_, _, err = c.RepoToken(ctx, "bob", "tggo", "iamhero.dev")
	require.ErrorIs(t, err, ErrAppNoAccess, "an installation bound to another tenant gives nothing")
	_, _, err = c.RepoToken(ctx, "alice", "tggo", "other")
	require.ErrorIs(t, err, ErrAppNoAccess, "not installed")
	_, _, err = c.RepoToken(ctx, "alice", "tggo/../x", "y")
	require.Error(t, err)

	pr, err := c.OpenPR(ctx, tok, "tggo", "iamhero.dev", "hero/HERO-1", "main", "t", "b")
	require.NoError(t, err)
	require.Equal(t, 9, pr.Number)
}

func TestValidPart(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"iamhero.dev", true}, {"my_repo-1", true}, {".github", true}, {"..foo", true},
		{".", false}, {"..", false}, {"", false}, {"a/b", false}, {"a b", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) { require.Equal(t, tt.want, validPart(tt.in)) })
	}
}

// A mirror fetch token can only read the repo (HERO-213).
func TestAppClient_ReadTokenOnlyReads(t *testing.T) {
	b64, key := testKey(t)
	var asked map[string]any
	srv := fakeGitHub(t, key, &asked)
	t.Cleanup(srv.Close)
	c, err := NewAppClient("123", b64, bound{42: {"alice"}})
	require.NoError(t, err)
	c.APIURL = srv.URL

	tok, _, err := c.ReadToken(context.Background(), "alice", "tggo", "iamhero.dev")
	require.NoError(t, err)
	require.Equal(t, "ghs_x", tok)
	require.Equal(t, []any{"iamhero.dev"}, asked["repositories"])
	require.Equal(t, map[string]any{"contents": "read"}, asked["permissions"])
	_, _, err = c.ReadToken(context.Background(), "bob", "tggo", "iamhero.dev")
	require.ErrorIs(t, err, ErrAppNoAccess, "bound to another tenant")
}
