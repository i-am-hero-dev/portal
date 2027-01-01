//go:build night

package runnercli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAttempt makes an attempt of a job of its own. The end of an attempt stops all that
// carries its name, so no other test, also of another run on this computer, may have it.
func newAttempt(t *testing.T) *testAttempt {
	t.Helper()
	job := make([]byte, 12)
	_, err := rand.Read(job)
	require.NoError(t, err)
	a := trainLoop(t, nil, "").testAttempt(hex.EncodeToString(job) + "-1")
	require.NoError(t, os.MkdirAll(a.root, 0o700))
	endWithTest(t, a)
	return a
}

// endWithTest ends the attempt also when the test fails before it does so itself.
func endWithTest(t *testing.T, a *testAttempt) {
	t.Helper()
	t.Cleanup(func() { assert.NoError(t, a.endWithin(context.Background(), time.Minute)) })
}
