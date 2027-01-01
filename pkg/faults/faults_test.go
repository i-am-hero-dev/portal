package faults_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/faults"
)

func TestTransport_LosesTheAnswerOfACallThatWasMade(t *testing.T) {
	var made []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		made = append(made, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	tr := faults.NewTransport(t, nil)
	client := &http.Client{Transport: tr}
	call := func(method, path string) error {
		req, err := http.NewRequestWithContext(context.Background(), method, srv.URL+path, http.NoBody)
		require.NoError(t, err)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		assert.Equal(t, http.StatusCreated, resp.StatusCode)
		return resp.Body.Close()
	}
	answered := 0
	lost := false
	tr.LoseAnswer(2, faults.Call(http.MethodPost, "/tags"))
	tr.After(2, faults.Call(http.MethodPost, "/tags"), func() { lost = true })
	tr.After(1, faults.Call(http.MethodGet, "/tags"), func() { answered = len(made) })

	require.NoError(t, call(http.MethodPost, "/tags"))
	require.NoError(t, call(http.MethodPost, "/other"), "another path does not count")
	require.NoError(t, call(http.MethodGet, "/tags"), "nor another method")
	assert.Equal(t, 3, answered, "after the call was made")
	require.ErrorIs(t, call(http.MethodPost, "/tags"), faults.ErrInjected)
	assert.Len(t, made, 4, "the server got it")
	assert.True(t, lost, "both rules of one call act")
	require.NoError(t, call(http.MethodPost, "/tags"), "once")
}

// watched is a test that notes its errors and its cleanup.
type watched struct {
	testing.TB
	cleanup []func()
	errors  int
	fatal   int
}

func (w *watched) Helper()               {}
func (w *watched) Cleanup(f func())      { w.cleanup = append(w.cleanup, f) }
func (w *watched) Errorf(string, ...any) { w.errors++ }
func (w *watched) Fatalf(string, ...any) {
	w.fatal++
	runtime.Goexit()
}

// body notes how often it was closed.
type body struct {
	io.Reader
	closed int
}

func (b *body) Close() error { b.closed++; return nil }

func TestTransport_ClosesTheBodyOfACallThatIsNotMade(t *testing.T) {
	made := 0
	tr := faults.NewTransport(t, faults.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		made++
		return nil, faults.ErrInjected
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b := &body{Reader: strings.NewReader("{}")}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1/tags", b)
	require.NoError(t, err)
	resp, err := tr.RoundTrip(req)
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, b.closed)
	assert.Zero(t, made)
}

func TestTransport_LosesAnAnswerWithoutABody(t *testing.T) {
	tr := faults.NewTransport(t, faults.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNoContent}, nil
	}))
	tr.LoseAnswer(1, faults.Call(http.MethodPost, "/tags"))
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://127.0.0.1/tags", http.NoBody)
	require.NoError(t, err)
	resp, err := tr.RoundTrip(req)
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}
	require.ErrorIs(t, err, faults.ErrInjected)
}

func TestFaults_AreCountedFromOne(t *testing.T) {
	post := faults.Call(http.MethodPost, "/tags")
	for name, register := range map[string]func(w *watched, n int){
		"lose":   func(w *watched, n int) { faults.NewTransport(w, nil).LoseAnswer(n, post) },
		"after":  func(w *watched, n int) { faults.NewTransport(w, nil).After(n, post, func() {}) },
		"cancel": func(w *watched, n int) { faults.CancelAfter(w, context.Background(), n) },
	} {
		for n, fatal := range map[int]int{-1: 1, 0: 1, 1: 0} {
			assert.Equal(t, fatal, fatals(t, func(w *watched) { register(w, n) }), "%s %d", name, n)
		}
	}
}

// fatals runs f as a test of its own, which Fatalf ends.
func fatals(t *testing.T, f func(*watched)) int {
	w, done := &watched{TB: t}, make(chan struct{})
	go func() {
		defer close(done)
		f(w)
	}()
	<-done
	for _, end := range w.cleanup {
		end()
	}
	return w.fatal
}

func TestTransport_AFaultThatNeverHappenedFailsTheTest(t *testing.T) {
	w := &watched{TB: t}
	faults.NewTransport(w, nil).LoseAnswer(1, faults.Call(http.MethodPost, "/tags"))
	for _, f := range w.cleanup {
		f()
	}
	assert.Equal(t, 1, w.errors)
}

func TestCancelAfter(t *testing.T) {
	ctx, step := faults.CancelAfter(t, context.Background(), 2)
	step()
	require.NoError(t, ctx.Err())
	step()
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	step()
}
