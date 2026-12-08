package demo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)


// TestMain removes the shared Mongo container if a test started one
// (HERO-291: pure tests such as TestEveryCollectionIsClassified run without
// Docker; only the tests that call testSession skip).
func TestMain(m *testing.M) {
	code := m.Run()
	dockermongo.StopShared()
	os.Exit(code)
}

// testSession connects to a database named after the test.
func testSession(t *testing.T) *mg.Session {
	t.Helper()
	// MongoDB limits a database name to 63 characters; test names can be longer.
	sum := sha256.Sum256([]byte(t.Name()))
	name := "test_demo_" + hex.EncodeToString(sum[:6])
	ses := mg.NewSessionBuilder(dockermongo.SharedURI(t), name)
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Database(name).Drop(context.Background()) })
	return ses
}

// newResetter returns a resetter on a fresh database with a fixed clock.
func newResetter(t *testing.T, blobs Blobs) (*Resetter, *mg.Session) {
	t.Helper()
	ses := testSession(t)
	r, err := New(ses, blobs, zap.NewNop())
	require.NoError(t, err)
	r.SetNow(func() time.Time { return time.Date(2026, 12, 1, 10, 17, 0, 0, time.UTC) })
	return r, ses
}
