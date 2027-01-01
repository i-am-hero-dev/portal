package temporaltest

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
)

// RecordMissing is the whole test that makes the missing histories of a package
// (see Record) on a Temporal server of its own. It runs only when asked: make
// record-histories.
func RecordMissing(t *testing.T, dir string, register func(worker.Worker), cases []Case, queues ...string) {
	t.Helper()
	if os.Getenv("RECORD_HISTORIES") == "" {
		t.Skip("records only when asked: make record-histories")
	}
	cli, err := exec.LookPath("temporal")
	require.NoError(t, err, "the Temporal CLI runs the server: brew install temporal")
	server, err := testsuite.StartDevServer(context.Background(), testsuite.DevServerOptions{ExistingPath: cli, LogLevel: "error"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Stop() })
	require.NoError(t, Record(t.Context(), server.FrontendHostPort(), dir, register, cases, queues...))
}
