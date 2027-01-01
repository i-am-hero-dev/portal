//go:build integration

package storage_test

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/demo"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

// testSession is a session on a database of the test.
func testSession(t *testing.T) *mg.Session {
	t.Helper()
	return dockermongo.OwnDatabase(t)
}

// newResetter returns a resetter on a fresh database with a fixed clock.
func newResetter(t *testing.T, blobs demo.Blobs) (*demo.Resetter, *mg.Session) {
	t.Helper()
	ses := testSession(t)
	return resetterOn(t, ses, blobs), ses
}

func resetterOn(t *testing.T, ses *mg.Session, blobs demo.Blobs) *demo.Resetter {
	t.Helper()
	r, err := demo.New(ses, blobs, zap.NewNop())
	require.NoError(t, err)
	r.SetNow(func() time.Time { return time.Date(2026, 12, 1, 10, 17, 0, 0, time.UTC) })
	return r
}
