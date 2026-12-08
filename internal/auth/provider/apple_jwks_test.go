package provider

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// jwksServer serves the public half of key under kid, like Apple's /auth/keys.
func jwksServer(t *testing.T, key *rsa.PublicKey, kid string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": kid, "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func signIDToken(t *testing.T, key *rsa.PrivateKey, kid string, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	require.NoError(t, err)
	return s
}

func TestApple_VerifyIDToken(t *testing.T) {
	good, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	attacker, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	srv := jwksServer(t, &good.PublicKey, "k1")

	a := NewApple("dev.iamhero.web", "team", "key", nil, "https://x/cb")
	a.keys = newAppleKeys(srv.URL)

	valid := func() jwt.MapClaims {
		return jwt.MapClaims{
			"iss": appleIssuer, "aud": "dev.iamhero.web", "sub": "001.abc",
			"email": "a@privaterelay.appleid.com", "email_verified": "true",
			"exp": time.Now().Add(time.Hour).Unix(),
		}
	}
	cases := []struct {
		name    string
		token   func() string
		wantErr bool
	}{
		{"genuine token", func() string { return signIDToken(t, good, "k1", valid()) }, false},
		{"signed by someone else", func() string { return signIDToken(t, attacker, "k1", valid()) }, true},
		{"unknown kid", func() string { return signIDToken(t, good, "nope", valid()) }, true},
		{"wrong audience", func() string { c := valid(); c["aud"] = "other"; return signIDToken(t, good, "k1", c) }, true},
		{"wrong issuer", func() string { c := valid(); c["iss"] = "https://evil"; return signIDToken(t, good, "k1", c) }, true},
		{"expired", func() string {
			c := valid()
			c["exp"] = time.Now().Add(-time.Hour).Unix()
			return signIDToken(t, good, "k1", c)
		}, true},
		{"unsigned (alg none)", func() string {
			s, e := jwt.NewWithClaims(jwt.SigningMethodNone, valid()).SignedString(jwt.UnsafeAllowNoneSignatureType)
			require.NoError(t, e)
			return s
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claims, err := a.verifyIDToken(t.Context(), tc.token())
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "001.abc", claims["sub"])
			assert.True(t, claimBool(claims, "email_verified"))
		})
	}
}

func TestClaimBool(t *testing.T) {
	assert.True(t, claimBool(jwt.MapClaims{"v": true}, "v"))
	assert.True(t, claimBool(jwt.MapClaims{"v": "true"}, "v"))
	assert.False(t, claimBool(jwt.MapClaims{"v": "false"}, "v"))
	assert.False(t, claimBool(jwt.MapClaims{}, "v"))
}
