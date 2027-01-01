// Package githubtest gives a test the real GitHub client over a GitHub of its own.
package githubtest

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/github"
	"iamhero.dev/pkg/faults"
)

type everybody struct{}

func (everybody) MayUse(context.Context, int64, string, *ghinstall.Use) error { return nil }

// App is the client of a GitHub App that is installed everywhere. It answers the
// calls for a token itself; api gets the others, and what is said of the calls of
// the returned Transport (lose an answer) holds for them.
func App(t testing.TB, api func(*http.Request) *http.Response) (*github.AppClient, *faults.Transport) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	block := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	app, err := github.NewAppClient("123", base64.StdEncoding.EncodeToString(block), everybody{})
	require.NoError(t, err)
	tr := faults.NewTransport(t, faults.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/installation"):
			return JSON(http.StatusOK, `{"id":42}`), nil
		case strings.HasSuffix(r.URL.Path, "/access_tokens"):
			return JSON(http.StatusCreated, `{"token":"ghs_x","expires_at":"2099-01-01T00:00:00Z"}`), nil
		}
		return api(r), nil
	}))
	app.SetTransport(tr)
	return app, tr
}

// JSON is an answer of GitHub.
func JSON(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
	}
}
