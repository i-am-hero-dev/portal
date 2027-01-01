package hookcli

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// No lock can be had, and the position file could be written. Another child may be at work.
func TestSendSeen_WithoutTheLockNothingIsSaved(t *testing.T) {
	for name, saved := range map[string]string{"no file": "", "a position": "0 " + sumOf(sha256.New())} {
		t.Run(name, func(t *testing.T) {
			cfg, _, got := refuseOnce(t)
			tr, state := filepath.Join(t.TempDir(), "t.jsonl"), offsetFile(cfg, "s1")
			require.NoError(t, os.Mkdir(state+".lock", 0o700))
			if saved != "" {
				require.NoError(t, os.WriteFile(state, []byte(saved), 0o600))
			}
			writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
			require.ErrorContains(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)), "open the lock")
			assert.Equal(t, [][]string{{idA}}, *got)
			if saved == "" {
				assert.NoFileExists(t, state)
				return
			}
			now, err := os.ReadFile(state) //nolint:gosec // a file of the test
			require.NoError(t, err)
			assert.Equal(t, saved, string(now))
		})
	}
}

// The position does not move, and more is written behind it than one scan reads.
func TestSendSeen_WithoutTheLockTheNewestIsConfirmed(t *testing.T) {
	cfg, _, got := refuseOnce(t)
	tr, state := filepath.Join(t.TempDir(), "t.jsonl"), offsetFile(cfg, "s1")
	require.NoError(t, savePosition(state, position{sum: sumOf(sha256.New())}))
	require.NoError(t, os.Mkdir(state+".lock", 0o700))
	writeLines(t, tr, `{"type":"assistant","message":{"content":"`+strings.Repeat("x", seenMaxRead)+`"}}`,
		`{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	require.ErrorContains(t, sendSeen(t.Context(), cfg, seenPayload(t, tr)), "open the lock")
	assert.Equal(t, [][]string{{idA}}, *got)
	assert.Zero(t, readOffset(state))
}
