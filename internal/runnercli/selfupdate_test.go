package runnercli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/release"
)

// updEnv is a runner binary in a temp folder, a signed release of "new"
// bytes and a selfUpdate wired to fakes. IAMHERO_RUNNER_CONFIG points the
// restart request at the temp folder, never at the real runner.
type updEnv struct {
	s      *selfUpdate
	exe    string
	upd    release.Update
	key    ed25519.PrivateKey
	binary []byte
	served []byte
}

func newUpdEnv(t *testing.T) *updEnv {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(dir, "runner.json"))
	e := &updEnv{exe: filepath.Join(dir, "iamhero"), binary: []byte("new binary")}
	require.NoError(t, os.WriteFile(e.exe, []byte("old binary"), 0o755)) //nolint:gosec // test executable
	pub, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	e.key, e.served = key, e.binary
	sum := sha256.Sum256(e.binary)
	e.upd = release.Update{
		Version: "bbbbbbb", Platform: Platform(), URL: "https://example.test/bin",
		CommitTime: time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC), SHA256: hex.EncodeToString(sum[:]),
	}
	e.upd.Sig = release.Sign(key, e.upd.Version, e.upd.Platform, e.upd.CommitTime, e.upd.SHA256)
	e.s = &selfUpdate{
		version: "aaaaaaa", commitTime: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC),
		pubKey: base64.StdEncoding.EncodeToString(pub), dataDir: dir, log: zap.NewNop(),
		exe: func() (string, error) { return e.exe, nil },
		download: func(context.Context, string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(e.served)), nil
		},
		runVersion: func(_ context.Context, bin string) (string, error) {
			b, err := os.ReadFile(bin) //nolint:gosec // test file
			if err != nil || !bytes.Equal(b, e.binary) {
				return "?", err
			}
			return "bbbbbbb", nil
		},
		failed: map[string]time.Time{},
	}
	return e
}

func (e *updEnv) content(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(e.exe)
	require.NoError(t, err)
	return string(b)
}

// S1: a signed newer release replaces the binary and asks for a restart.
func TestSelfUpdate_AppliesSignedRelease(t *testing.T) {
	e := newUpdEnv(t)
	require.NoError(t, e.s.apply(context.Background(), &e.upd))
	require.Equal(t, "new binary", e.content(t))
	require.True(t, restartRequested(e.s.dataDir), "drain and restart requested")
	_, err := os.Stat(filepath.Join(filepath.Dir(e.exe), updateTempName))
	require.True(t, os.IsNotExist(err), "no temp file left")
}

// S2: anything that does not check out leaves the old binary and no
// restart: a bad signature, other bytes than signed, a binary that reports
// another version.
func TestSelfUpdate_RefusesAndKeepsOldBinary(t *testing.T) {
	cases := map[string]func(e *updEnv){
		"signed with another key": func(e *updEnv) {
			_, other, _ := ed25519.GenerateKey(nil)
			e.upd.Sig = release.Sign(other, e.upd.Version, e.upd.Platform, e.upd.CommitTime, e.upd.SHA256)
		},
		"bytes differ from the signed sha": func(e *updEnv) { e.served = []byte("evil binary") },
		"reports another version": func(e *updEnv) {
			e.upd.Version = "ccccccc"
			e.upd.Sig = release.Sign(e.key, "ccccccc", e.upd.Platform, e.upd.CommitTime, e.upd.SHA256)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			e := newUpdEnv(t)
			change(e)
			require.Error(t, e.s.apply(context.Background(), &e.upd))
			require.Equal(t, "old binary", e.content(t))
			require.False(t, restartRequested(e.s.dataDir))
		})
	}
}

// S3: offer ignores what is not for this machine, older than its build or
// turned off; a failure becomes a doctor line.
func TestSelfUpdate_OfferRules(t *testing.T) {
	e := newUpdEnv(t)
	other := e.upd
	other.Platform = "linux/amd64"
	if Platform() == "linux/amd64" {
		other.Platform = "darwin/arm64"
	}
	older := e.upd
	older.CommitTime = e.s.commitTime.Add(-time.Hour)
	for _, u := range []*release.Update{nil, &other, &older} {
		e.s.offer(context.Background(), u)
		require.False(t, e.s.busy)
	}
	e.s.off = true
	e.s.offer(context.Background(), &e.upd)
	require.False(t, e.s.busy, "noUpdate machine")
	require.Equal(t, "old binary", e.content(t))

	e.s.off, e.served = false, []byte("evil")
	e.s.offer(context.Background(), &e.upd)
	require.Eventually(t, func() bool { c := e.s.check(); return c != nil && c.Level == "warn" }, 5*time.Second, 10*time.Millisecond)
	require.Contains(t, e.s.check().Detail, "update to bbbbbbb failed, still on aaaaaaa")
}
