package safehttp

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateWebhookURL(t *testing.T) {
	for _, u := range AcceptedURLs() {
		assert.NoError(t, ValidateWebhookURL(u), u)
	}
	for _, u := range RefusedURLs() {
		assert.Error(t, ValidateWebhookURL(u), u)
	}
}

// A name that resolves to any refused range is refused too (DNS rebinding at
// save time), and a public answer is accepted; the lookup is injected.
func TestResolvesPublicWith_RefusesNamesThatResolveToRefusedRanges(t *testing.T) {
	answer := func(ip string) Lookup {
		return func(context.Context, string) ([]net.IPAddr, error) { return []net.IPAddr{{IP: net.ParseIP(ip)}}, nil }
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "169.254.169.254", "100.100.100.200", "0.1.2.3", "198.18.0.1", "240.0.0.1", "64:ff9b::a00:1", "2002:a00:1::", "::ffff:10.0.0.1"} {
		assert.ErrorIs(t, ResolvesPublicWith(context.Background(), "https://rebind.example.com/x", answer(ip)), errPrivateAddress, ip)
	}
	assert.NoError(t, ResolvesPublicWith(context.Background(), "https://hooks.example.com/x", answer("93.184.216.34")))
	// The static rule runs first: a refused URL never reaches the lookup.
	failing := func(context.Context, string) ([]net.IPAddr, error) { t.Fatal("lookup called"); return nil, nil }
	for _, u := range RefusedURLs() {
		assert.Error(t, ResolvesPublicWith(context.Background(), u, failing), u)
	}
}

func TestClient_RefusesLoopbackAtDialTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// The default client reaches the local server…
	resp, err := http.Get(srv.URL)
	require.NoError(t, err)
	_ = resp.Body.Close()

	// …the safe client refuses it even though no static check ran first.
	resp, err = NewClient(2 * time.Second).Get(srv.URL)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.Error(t, err)
	assert.Contains(t, err.Error(), "private or local address")
}
