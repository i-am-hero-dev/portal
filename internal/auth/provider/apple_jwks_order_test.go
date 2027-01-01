package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// rotatingKeys is Apple before and after a key rotation: the first request
// gets the set with the key "old" after 5 seconds, every later one the set
// with the key "new" after 1 second.
type rotatingKeys struct{ requests int }

func (r *rotatingKeys) RoundTrip(req *http.Request) (*http.Response, error) {
	r.requests++
	kid, delay := "new", time.Second
	if r.requests == 1 {
		kid, delay = "old", 5*time.Second
	}
	time.Sleep(delay)
	body := fmt.Sprintf(`{"keys":[{"kty":"RSA","kid":%q,"n":"AQAB","e":"AQAB"}]}`, kid)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func TestAppleKeys_LateAnswerKeepsNewerKeys(t *testing.T) {
	for _, tc := range []struct {
		early string // the key the sign-in with the late answer asks for
		found bool
	}{{"new", true}, {"old", false}} {
		t.Run(tc.early, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				apple := &rotatingKeys{}
				k := newAppleKeys(appleKeysURL)
				k.client.Transport = apple
				early := make(chan error, 1)
				go func() {
					_, err := k.key(ctx, tc.early)
					early <- err
				}()
				synctest.Wait()
				_, err := k.key(ctx, "new")
				require.NoError(t, err)

				// The late answer has the old set; the newer one decides.
				err = <-early
				require.Equal(t, tc.found, err == nil, "%v", err)
				_, err = k.key(ctx, "new")
				require.NoError(t, err)
				require.Equal(t, 2, apple.requests, "the new key is still cached")

				// The cache still ages and is refreshed as before.
				time.Sleep(appleKeysTTL)
				_, err = k.key(ctx, "new")
				require.NoError(t, err)
				require.Equal(t, 3, apple.requests)
			})
		})
	}
}
