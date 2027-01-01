package webhook

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func tsAt(d time.Duration) string { return strconv.FormatInt(utc.Now().Add(d).Unix(), 10) }

func TestCheckSignature_Timestamped(t *testing.T) {
	secret, body := []byte("s3cret"), []byte(`{"text":"hi"}`)

	ts := tsAt(0)
	require.NoError(t, checkSignature(secret, body, SignTimestamped("s3cret", ts, body), ts))

	// Replay: a genuine request older than the window is refused.
	old := tsAt(-10 * time.Minute)
	err := checkSignature(secret, body, SignTimestamped("s3cret", old, body), old)
	require.ErrorIs(t, err, errStaleTimestamp)
	future := tsAt(10 * time.Minute)
	err = checkSignature(secret, body, SignTimestamped("s3cret", future, body), future)
	require.ErrorIs(t, err, errStaleTimestamp)

	// The timestamp is signed: changing it breaks the MAC.
	err = checkSignature(secret, body, SignTimestamped("s3cret", old, body), ts)
	require.ErrorIs(t, err, ErrBadSignature)
	err = checkSignature(secret, body, Sign("s3cret", body), ts)
	require.ErrorIs(t, err, ErrBadSignature, "an old-style MAC with a timestamp header is not valid")
	err = checkSignature(secret, body, Sign("s3cret", body), "abc")
	require.ErrorIs(t, err, ErrBadSignature)
}

// The old body-only signature (no timestamp) is refused.
func TestCheckSignature_NoTimestampRefused(t *testing.T) {
	secret, body := []byte("s3cret"), []byte("x")
	require.ErrorIs(t, checkSignature(secret, body, Sign("s3cret", body), ""), ErrBadSignature)
}
