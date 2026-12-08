package safehttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateWebhookURL(t *testing.T) {
	ok := []string{"https://hooks.example.com/x", "https://8.8.8.8/hook"}
	bad := []string{
		"http://hooks.example.com/x", "https://localhost/x", "https://127.0.0.1/x",
		"https://10.0.0.5/x", "https://169.254.169.254/latest/meta-data", "https://[::1]/x",
		"https://user:pw@hooks.example.com/x", "https://printer.local/x", "ftp://x", "not a url",
		"https://100.100.100.200/x", "https://0.1.2.3/x", "https://192.0.0.8/x", "https://198.18.0.1/x",
		"https://240.0.0.1/x", "https://[64:ff9b::a00:1]/x", "https://[2002:a00:1::]/x",
		"https://[::ffff:10.0.0.1]/x", "https://[::ffff:100.64.0.1]/x",
	}
	for _, u := range ok {
		assert.NoError(t, ValidateWebhookURL(u), u)
	}
	for _, u := range bad {
		assert.Error(t, ValidateWebhookURL(u), u)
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
