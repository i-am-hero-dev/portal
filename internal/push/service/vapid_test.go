package service_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/push/model"
	"iamhero.dev/internal/push/service"
)

// A real key pair and a real browser-style subscription key: the sender gets as
// far as the HTTP request, and the SSRF-safe client refuses a loopback target
// at dial time even though the endpoint check was skipped here.
func TestVAPID_Send_RefusesLoopbackAtDialTime(t *testing.T) {
	hit := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	t.Cleanup(srv.Close)

	priv, pub, err := webpush.GenerateVAPIDKeys()
	require.NoError(t, err)
	browser, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	auth := make([]byte, 16)
	_, err = rand.Read(auth)
	require.NoError(t, err)

	v := service.NewVAPID(pub, priv, "mailto:me@example.com")
	status, err := v.Send(context.Background(), &model.Subscription{
		Endpoint: srv.URL + "/push",
		P256dh:   base64.RawURLEncoding.EncodeToString(browser.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(auth),
	}, []byte(`{"title":"x"}`))
	require.Error(t, err)
	require.Zero(t, status)
	require.False(t, hit, "the request never reached the loopback server")
}
