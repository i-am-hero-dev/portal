package provider

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// provider's side of a login: what each path answers, and how it hangs.
type fakeProvider struct {
	answers map[string]string
	delay   time.Duration // before every answer
	silent  string        // this path never answers
	stuck   string        // this path sends its headers and then nothing
}

func (f *fakeProvider) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx := r.Context()
	wait := time.After(f.delay)
	if r.URL.Path == f.silent {
		wait = nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-wait:
	}
	var body io.Reader = strings.NewReader(f.answers[r.URL.Path])
	if r.URL.Path == f.stuck {
		body = stuckBody{ctx}
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(body), Request: r}, nil
}

// stuckBody blocks until the request is given up.
type stuckBody struct{ ctx context.Context }

func (b stuckBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

// loginCase is one provider with the paths its login asks, in order.
type loginCase struct {
	provider Provider
	answers  func() map[string]string // built inside the bubble: its clock differs
	paths    []string
	want     UserInfo
}

func loginCases(t *testing.T) map[string]loginCase {
	t.Helper()
	const token = `{"access_token":"at","refresh_token":"rt","token_type":"bearer","expires_in":3600}`
	fixed := func(m map[string]string) func() map[string]string { return func() map[string]string { return m } }

	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(ec)
	require.NoError(t, err)
	signer, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	apple := NewApple("web", "team", "key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), "https://x/cb")

	return map[string]loginCase{
		"github": {
			provider: NewGitHub("id", "secret", "https://x/cb"),
			paths:    []string{"/login/oauth/access_token", "/user"},
			answers:  fixed(map[string]string{"/login/oauth/access_token": token, "/user": `{"id":7,"login":"alice","email":"alice@example.com","avatar_url":"https://a/7"}`}),
			want:     UserInfo{ExternalID: "7", Email: "alice@example.com", EmailVerified: true, DisplayName: "alice", AvatarURL: "https://a/7"},
		},
		"google": {
			provider: NewGoogle("id", "secret", "https://x/cb"),
			paths:    []string{"/token", "/oauth2/v2/userinfo"},
			answers:  fixed(map[string]string{"/token": token, "/oauth2/v2/userinfo": `{"id":"8","email":"alice@example.com","verified_email":true,"name":"Alice","picture":"https://a/8"}`}),
			want:     UserInfo{ExternalID: "8", Email: "alice@example.com", EmailVerified: true, DisplayName: "Alice", AvatarURL: "https://a/8"},
		},
		"apple": {
			provider: apple,
			paths:    []string{"/auth/token", "/auth/keys"},
			answers: func() map[string]string {
				id := signIDToken(t, signer, "k1", jwt.MapClaims{"iss": appleIssuer, "aud": "web", "sub": "9", "email": "alice@example.com", "email_verified": "true", "exp": time.Now().Add(time.Hour).Unix()})
				keys, mErr := json.Marshal(map[string]any{"keys": []map[string]string{{
					"kty": "RSA", "kid": "k1", "n": base64.RawURLEncoding.EncodeToString(signer.N.Bytes()),
					"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(signer.E)).Bytes()),
				}}})
				require.NoError(t, mErr)
				return map[string]string{"/auth/token": `{"id_token":"` + id + `","access_token":"at","refresh_token":"rt","expires_in":3600}`, "/auth/keys": string(keys)}
			},
			want: UserInfo{ExternalID: "9", Email: "alice@example.com", EmailVerified: true},
		},
	}
}

// login runs one Exchange against f and tells how long it took.
func login(t *testing.T, c *loginCase, f *fakeProvider) (info *UserInfo, tokens *TokenPair, took time.Duration, err error) {
	t.Helper()
	f.answers = c.answers()
	loginHTTP.Transport = f
	defer func() { loginHTTP.Transport = nil }()
	if a, ok := c.provider.(*Apple); ok {
		a.keys = newAppleKeys(appleKeysURL)
		a.keys.client.Transport = f
	}
	start := time.Now()
	info, tokens, err = c.provider.Exchange(context.Background(), "code")
	return info, tokens, time.Since(start), err
}

// A provider that hangs at any point of the login ends it with an error after
// ten seconds in all, also when an earlier answer took most of them.
func TestLogin_HungProviderTimesOut(t *testing.T) {
	for name, c := range loginCases(t) {
		for _, path := range c.paths {
			for kind, f := range map[string]*fakeProvider{
				"never answers":           {silent: path},
				"stops after the headers": {stuck: path},
				"never answers, slow":     {silent: path, delay: 6 * time.Second},
			} {
				t.Run(name+path+" "+kind, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						_, _, took, err := login(t, &c, f)
						require.ErrorContains(t, err, "deadline exceeded") // oauth2 keeps only the text
						require.Equal(t, 10*time.Second, took)
					})
				})
			}
		}
	}
}

func TestLogin_NormalAnswer(t *testing.T) {
	for name, c := range loginCases(t) {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				info, tokens, _, err := login(t, &c, &fakeProvider{delay: time.Second})
				require.NoError(t, err)
				require.Equal(t, c.want, *info)
				require.Equal(t, "at", tokens.AccessToken)
				require.Equal(t, "rt", tokens.RefreshToken)
				require.NotEmpty(t, tokens.Expiry)
			})
		})
	}
}

// Two Apple sign-ins need the keys while Apple hangs: the one with less time
// left ends at its own deadline, not at the other one's.
func TestAppleKeys_WaiterKeepsItsOwnDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAppleKeys(appleKeysURL)
		k.client.Transport = &fakeProvider{silent: "/auth/keys"}
		start := time.Now()
		first := make(chan error, 1)
		go func() {
			_, err := k.key(context.Background(), "k1")
			first <- err
		}()
		synctest.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err := k.key(ctx, "k1")
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, 3*time.Second, time.Since(start))
		require.Error(t, <-first)
		require.Equal(t, 10*time.Second, time.Since(start))
	})
}
