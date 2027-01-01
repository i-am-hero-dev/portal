package runnercli

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// serveUnix answers on a unix socket until the test ends.
func serveUnix(t *testing.T, path string, h http.HandlerFunc) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	l, err := net.Listen("unix", path)
	require.NoError(t, err)
	srv := &http.Server{Handler: h}       //nolint:gosec // a test server on a unix socket
	go func() { _ = srv.Serve(l) }()      //nolint:errcheck // ends with the test
	t.Cleanup(func() { _ = srv.Close() }) //nolint:errcheck // nothing to report
}

func TestKeeperCleanup_AContainerWithAnAgentKeepsItsKeeper(t *testing.T) {
	d := newLeftDesk(t)
	d.row.Spec.Options["backend"] = SandboxDocker
	d.save()
	sock := filepath.Join(d.data, "docker.sock")
	t.Setenv("DOCKER_HOST", "unix://"+sock)
	d.clean(http.StatusOK, d.run) // Docker does not answer
	folder, row := d.left()
	require.True(t, folder && row)

	state := "running"
	serveUnix(t, sock, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete:
			if strings.Contains(r.URL.Path, "/containers/") {
				state = ""
			}
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/containers/json") && state != "":
			_, _ = w.Write([]byte(`[{"Id":"a","State":"` + state + `"}]`)) //nolint:errcheck // the test sees what stays
		default:
			_, _ = w.Write([]byte(`[]`)) //nolint:errcheck // see above
		}
	})
	d.clean(http.StatusOK, d.run)
	folder, row = d.left()
	require.True(t, folder && row)
	require.Equal(t, "running", state, "a working agent is left alone")

	state = "exited"
	d.clean(http.StatusOK, d.run)
	d.gone()
	require.Empty(t, state, "the exited container goes with its keeper")
}

func TestKeeperCleanup_ACodexTurnInItsDaemonKeepsItsKeeper(t *testing.T) {
	for status, goes := range map[string]bool{"active": false, "idle": true, "unanswered": false} {
		t.Run(status, func(t *testing.T) {
			d := newLeftDesk(t)
			require.NoError(t, os.RemoveAll(filepath.Join(keeperBase(d.data, d.run), "1")))
			d.write("thread", "thread-1")
			d.row.Spec.Options["pipeline"], d.row.Spec.Options["daemon"] = model.CodexPipeline, "instance-1"
			d.row.Recovery, d.row.Spec.WorkDir = &agent.Recovery{Active: true}, d.data
			d.save()
			sock, err := codexSocket(d.data, "instance-1")
			require.NoError(t, err)
			serveUnix(t, sock, fakeThreadServer(status))
			d.clean(http.StatusOK, d.run)
			folder, row := d.left()
			require.Equal(t, !goes, folder && row)
		})
	}
}

func TestKeeperCleanup_AHungDockerIsWaitedForOnce(t *testing.T) {
	d := newLeftDesk(t)
	d.row.Spec.Options["backend"] = SandboxDocker
	d.save()
	other := *d
	other.run = "ffffffffffffffffffffffff"
	other.row.Spec = host.Spec{ID: "session-" + other.run, Options: map[string]string{"runID": other.run, "pipeline": keeperPipeline, "backend": SandboxDocker}}
	other.save()
	sock := filepath.Join(d.data, "docker.sock")
	t.Setenv("DOCKER_HOST", "unix://"+sock)
	var asked atomic.Int32
	serveUnix(t, sock, func(_ http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		<-r.Context().Done()
	})
	old := cleanupWait
	cleanupWait = 500 * time.Millisecond
	t.Cleanup(func() { cleanupWait = old })
	d.clean(http.StatusOK, d.run, other.run)
	require.EqualValues(t, 1, asked.Load(), "the time is up for the second run too")
	rows, _ := d.reg.Load()
	require.Len(t, rows, 2)
}
