package service

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/model"
	"iamhero.dev/internal/push/testutil"
)

// A push service that takes the request and hangs up without an answer leaves
// the outcome unknown; one that cannot be reached at all is a plain failure.
func TestVAPID_UnansweredPushIsUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if assert.NoError(t, err) {
			assert.NoError(t, conn.Close())
		}
	}))
	t.Cleanup(srv.Close)
	priv, pub, err := webpush.GenerateVAPIDKeys()
	require.NoError(t, err)
	browser, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	sub := &model.Subscription{
		Endpoint: srv.URL,
		P256dh:   base64.RawURLEncoding.EncodeToString(browser.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
	}
	v := NewVAPID(pub, priv, "mailto:me@example.com")
	v.client = srv.Client() // the safe client refuses loopback

	s := New(&testutil.MemStore{}, v, pub, zap.NewNop())
	res := s.dispatch(context.Background(), []*model.Subscription{sub}, Payload{Title: "T"})
	assert.Equal(t, Result{Failed: 1, Unknown: 1}, res)

	srv.Close()
	_, err = v.Send(context.Background(), sub, []byte("{}"))
	require.Error(t, err)
	assert.NotErrorIs(t, err, push.ErrOutcomeUnknown)
}
