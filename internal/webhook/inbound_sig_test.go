package webhook

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func tsAt(d time.Duration) string { return strconv.FormatInt(utc.Now().Add(d).Unix(), 10) }

func TestCheckSignature_Timestamped(t *testing.T) {
	secret, body := []byte("s3cret"), []byte(`{"text":"hi"}`)

	ts := tsAt(0)
	legacy, err := checkSignature(secret, body, SignTimestamped("s3cret", ts, body), ts)
	require.NoError(t, err)
	assert.False(t, legacy)

	// Replay: a genuine request older than the window is refused.
	old := tsAt(-10 * time.Minute)
	_, err = checkSignature(secret, body, SignTimestamped("s3cret", old, body), old)
	require.ErrorIs(t, err, errStaleTimestamp)
	future := tsAt(10 * time.Minute)
	_, err = checkSignature(secret, body, SignTimestamped("s3cret", future, body), future)
	require.ErrorIs(t, err, errStaleTimestamp)

	// The timestamp is signed: changing it breaks the MAC.
	_, err = checkSignature(secret, body, SignTimestamped("s3cret", old, body), ts)
	require.ErrorIs(t, err, ErrBadSignature)
	_, err = checkSignature(secret, body, Sign("s3cret", body), ts)
	require.ErrorIs(t, err, ErrBadSignature, "an old-style MAC with a timestamp header is not valid")
	_, err = checkSignature(secret, body, Sign("s3cret", body), "abc")
	require.ErrorIs(t, err, ErrBadSignature)
}

func TestCheckSignature_LegacyWindow(t *testing.T) {
	secret, body := []byte("s3cret"), []byte("x")
	legacy, err := checkSignature(secret, body, Sign("s3cret", body), "")
	require.NoError(t, err, "legacy still accepted before the sunset date")
	assert.True(t, legacy)

	prev := LegacySignatureUntil
	t.Cleanup(func() { LegacySignatureUntil = prev })
	LegacySignatureUntil = utc.Now().Add(-time.Hour)
	_, err = checkSignature(secret, body, Sign("s3cret", body), "")
	require.ErrorIs(t, err, ErrBadSignature, "legacy refused after the sunset date")
}
