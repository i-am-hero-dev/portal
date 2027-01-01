package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	// testLabel marks the containers, networks and volumes of an attempt.
	testLabel = "iamhero.test-job"
	// dockerNote in the folder of an attempt holds the address of the Docker it used.
	dockerNote = "docker-address"
	// noDocker is where a test command looks for Docker when the machine has none.
	noDocker = "unix:///nonexistent/docker.sock"
)

// testDocker is the Docker socket of one attempt. It passes everything on to the
// machine's Docker and puts the label of the attempt on what is created, so the end of
// the job removes exactly that and nothing of the other jobs, agents or the owner.
type testDocker struct {
	mark, note string // the label's value; the file of dockerNote
	addr       string // the machine's Docker
	socket     string
	srv        *http.Server
	transport  *http.Transport
	log        *zap.Logger

	mu     sync.Mutex
	closed bool
	making sync.WaitGroup // creations on their way
}

// dockerAddress is the Docker that the docker command of this user talks to.
func dockerAddress(ctx context.Context) (string, error) {
	if at := os.Getenv("DOCKER_HOST"); at != "" {
		return at, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := execOutput(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
	if err != nil {
		return "", fmt.Errorf("find Docker: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// startTestDocker opens the socket for the attempt that has the folder root.
func startTestDocker(addr, mark, root string, log *zap.Logger) (*testDocker, error) {
	at, err := url.Parse(addr)
	if err != nil {
		return nil, fmt.Errorf("address of Docker: %w", err)
	}
	network, target := at.Scheme, at.Host
	switch {
	case network == "unix":
		target = at.Path
	case network != "tcp" || os.Getenv("DOCKER_TLS_VERIFY") != "":
		return nil, fmt.Errorf("test jobs cannot use Docker over %s", at.Scheme)
	}
	dir, err := os.MkdirTemp("/tmp", "iamhero-test-") // the path of a unix socket must be short
	if err != nil {
		return nil, fmt.Errorf("folder of the Docker socket: %w", err)
	}
	d := &testDocker{mark: mark, note: filepath.Join(root, dockerNote), addr: addr, socket: filepath.Join(dir, "docker.sock"), log: log}
	d.transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, target)
		},
		IdleConnTimeout: 30 * time.Second, // one that comes back after close
	}
	ln, err := net.Listen("unix", d.socket) //nolint:noctx // local, returns at once
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open the Docker socket: %w", err), os.RemoveAll(dir))
	}
	quiet, err := zap.NewStdLogAt(log, zap.DebugLevel)
	if err != nil {
		return nil, errors.Join(err, ln.Close(), os.RemoveAll(dir))
	}
	proxy := &httputil.ReverseProxy{
		Rewrite:       func(r *httputil.ProxyRequest) { r.Out.URL.Scheme, r.Out.URL.Host = "http", "docker" },
		Transport:     d.transport,
		FlushInterval: -1, // logs and events are streams
		ErrorLog:      quiet,
	}
	d.srv = &http.Server{Handler: d.handler(proxy), ReadHeaderTimeout: time.Minute, ErrorLog: quiet}
	go func() {
		if serr := d.srv.Serve(ln); !errors.Is(serr, http.ErrServerClosed) {
			log.Warn("the Docker socket of the tests", zap.Error(serr))
		}
	}()
	return d, nil
}

var dockerCreateRe = regexp.MustCompile(`^(/v[0-9.]+)?/(containers|networks|volumes)/create$`)

func (d *testDocker) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !dockerCreateRe.MatchString(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if !d.creating() {
			http.Error(w, `{"message":"the test job ended"}`, http.StatusServiceUnavailable)
			return
		}
		defer d.making.Done()
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
		if err == nil {
			body, err = labelled(body, d.mark)
		}
		if err != nil {
			http.Error(w, `{"message":"the request of the test job cannot be read"}`, http.StatusBadRequest)
			return
		}
		if err = os.WriteFile(d.note, []byte(d.addr), 0o600); err != nil {
			http.Error(w, `{"message":"the runner cannot note that Docker is used"}`, http.StatusInternalServerError)
			return
		}
		// Not cancelled with the client: a creation that Docker has begun must be over
		// before the end of the job looks for what is there.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		r = r.WithContext(ctx)
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		r.Header.Del("Content-Length")
		next.ServeHTTP(w, r)
	})
}

func (d *testDocker) creating() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	d.making.Add(1)
	return true
}

// labelled adds the label to the body of a create request.
func labelled(body []byte, mark string) ([]byte, error) {
	in := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &in); err != nil {
			return nil, err
		}
	}
	labels := map[string]string{}
	for k, v := range in {
		if strings.EqualFold(k, "Labels") { // Docker reads the names of fields in any case
			if err := json.Unmarshal(v, &labels); err != nil {
				return nil, err
			}
			delete(in, k)
		}
	}
	if labels == nil { // "Labels": null
		labels = map[string]string{}
	}
	labels[testLabel] = mark
	raw, err := json.Marshal(labels)
	if err != nil {
		return nil, err
	}
	if in == nil { // the body was null
		in = map[string]json.RawMessage{}
	}
	in["Labels"] = raw
	return json.Marshal(in)
}

// close refuses new creations, waits for those on their way and closes the socket and
// the connections to Docker. It can be called again after an error.
func (d *testDocker) close() error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.making.Wait()
	if err := d.srv.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		d.log.Debug("close the Docker socket of the tests", zap.Error(err)) // nobody can use it without its folder
	}
	d.transport.CloseIdleConnections()
	if err := os.RemoveAll(filepath.Dir(d.socket)); err != nil {
		return fmt.Errorf("remove the Docker socket of the tests: %w", err)
	}
	return nil
}

// removeTestDocker removes what carries the label from the Docker at addr. No error:
// nothing is left.
func removeTestDocker(ctx context.Context, run cmdOutput, addr, mark string) error {
	const network = "network"
	for _, kind := range []struct{ list, remove []string }{ // a network goes only after its containers
		{[]string{"ps", "-aq"}, []string{"rm", "-f", "-v"}},
		{[]string{network, "ls", "-q"}, []string{network, "rm"}},
		{[]string{"volume", "ls", "-q"}, []string{"volume", "rm", "-f"}},
	} {
		left := func() ([]string, error) {
			out, err := run(ctx, "docker", append(append([]string{"-H", addr}, kind.list...), "--filter", "label="+testLabel+"="+mark)...)
			if err != nil {
				return nil, fmt.Errorf("docker %s: %w", kind.list[0], err)
			}
			return strings.Fields(out), nil
		}
		ids, err := left()
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			continue
		}
		_, rerr := run(ctx, "docker", append(append([]string{"-H", addr}, kind.remove...), ids...)...)
		if ids, err = left(); err != nil || len(ids) > 0 {
			return errors.Join(fmt.Errorf("docker %s left %v", strings.Join(kind.remove, " "), ids), rerr, err)
		}
	}
	return nil
}
