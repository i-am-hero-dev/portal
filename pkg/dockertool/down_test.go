package dockertool

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ory/dockertest/v3"
	"github.com/ory/dockertest/v3/docker"
	"github.com/stretchr/testify/require"
)

// fakeDocker answers every request with answer.
func fakeDocker(t *testing.T, answer http.HandlerFunc) *dockertest.Pool {
	t.Helper()
	srv := httptest.NewServer(answer)
	t.Cleanup(srv.Close)
	pool, err := dockertest.NewPool(srv.URL)
	require.NoError(t, err)
	return pool
}

func TestExplain(t *testing.T) {
	cause := errors.New("EOF")
	up := fakeDocker(t, func(http.ResponseWriter, *http.Request) {})
	require.NoError(t, Explain(up, nil))
	require.Equal(t, cause, Explain(up, cause), "Docker answers: the error is the container's")

	down := fakeDocker(t, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	err := Explain(down, cause)
	require.ErrorIs(t, err, ErrDockerDown)
	require.ErrorIs(t, err, cause)
	require.Equal(t, err, Explain(down, err), "said once")

	answered := &docker.Error{Status: http.StatusInternalServerError, Message: "port is already allocated"}
	require.Equal(t, error(answered), Explain(down, answered), "an error from Docker itself is an answer")
}

func TestAnswers_SlowAndHung(t *testing.T) {
	defer func(d time.Duration) { pingWait = d }(pingWait)
	pingWait = 200 * time.Millisecond

	var asked atomic.Bool // the second request can come while the first still waits
	slow := fakeDocker(t, func(_ http.ResponseWriter, r *http.Request) {
		if !asked.Swap(true) {
			<-r.Context().Done()
		}
	})
	require.NoError(t, Answers(slow), "one slow answer is not an outage")

	hung := fakeDocker(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	require.ErrorIs(t, Answers(hung), ErrDockerDown)
}

// The test binary runs itself: whether Docker answers is asked once in a
// process.
func TestSkipIfUnavailable_DockerDied(t *testing.T) {
	if os.Getenv("TEST_DOCKER_CHILD") == "1" {
		SkipIfUnavailable(t)
		return
	}
	for state, fails := range map[string]bool{" ": false, "28.0.0 mongo:7=sha256:0 ": true} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSkipIfUnavailable_DockerDied$", "-test.v") //nolint:gosec // this test binary
		cmd.Env = append(os.Environ(), "TEST_DOCKER_CHILD=1", "TEST_DOCKER="+state, "DOCKER_HOST=unix:///nonexistent/docker.sock")
		out, err := cmd.CombinedOutput()
		require.Equal(t, fails, err != nil, "TEST_DOCKER=%q: %s", state, out)
		if fails {
			require.Contains(t, string(out), ErrDockerDown.Error())
		} else {
			require.Contains(t, string(out), "SKIP")
		}
	}
}
