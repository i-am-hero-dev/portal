package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeDocker records docker calls; on "run ... verify-browser" it writes
// result (when set) into the folder mounted at /out and exits with code.
type fakeDocker struct {
	mu     sync.Mutex
	calls  []string
	result string
	code   int
	// appExit: the app's container exits at once with this code; the
	// browser run then lasts until the runner removes the browser.
	appExit  string
	noMemory bool // Docker says that the container was ended for want of memory
	removed  chan struct{}
	once     sync.Once
}

// called is a copy of the calls so far: the watch of the app may still remove its
// containers when the check has returned.
func (f *fakeDocker) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeDocker) run(ctx context.Context, args ...string) (out string, code int, err error) {
	if len(args) > 0 && args[0] == "wait" {
		if f.appExit != "" {
			return f.appExit + "\n", 0, nil
		}
		<-ctx.Done() // the app keeps running
		return "", 0, ctx.Err()
	}
	if f.appExit != "" && len(args) == 3 && args[0] == "rm" && strings.HasSuffix(args[2], "-browser") {
		// Removed twice now: by the app watch, then by the check's own
		// cleanup that runs on every exit.
		f.once.Do(func() { close(f.removed) })
	}
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(args, " "))
	f.mu.Unlock()
	if len(args) > 0 && args[0] == "run" && containsString(args, BrowserImage) && f.appExit != "" {
		<-f.removed
		return "", 137, nil
	}
	if len(args) > 0 && args[0] == "run" && containsString(args, BrowserImage) {
		for i, a := range args {
			if a == "-v" && strings.HasSuffix(args[i+1], ":/out") && f.result != "" {
				dir := strings.TrimSuffix(args[i+1], ":/out")
				_ = os.WriteFile(filepath.Join(dir, "result.json"), []byte(f.result), 0o600)     //nolint:gosec // G703: the test's temp folder
				_ = os.WriteFile(filepath.Join(dir, "root-390-light.png"), []byte("png"), 0o600) //nolint:gosec // G703: the test's temp folder
			}
		}
		return "checked\n", f.code, nil
	}
	if len(args) > 0 && args[0] == "inspect" && f.noMemory {
		return "true\n", 0, nil
	}
	if len(args) > 0 && args[0] == "logs" {
		return "listen tcp 127.0.0.1:3000: only on localhost\n", 0, nil
	}
	return "", 0, nil
}

func startPlan(t *testing.T) *VerifyPlan {
	t.Helper()
	b := &BrowserSpec{Start: "go run ./cmd/hub", Port: 3000, Pages: []string{"/", "/today"}}
	require.NoError(t, b.fill())
	return &VerifyPlan{Folder: t.TempDir(), Image: "iamhero/verify-go:2", Browser: b}
}

func TestBrowserCheck_StartMode(t *testing.T) {
	fd := &fakeDocker{code: 1, result: `{"pass":false,"views":[
{"path":"/today","width":390,"theme":"light","problems":[{"kind":"scroll","detail":"page is 420px wide"}]},
{"path":"/today","width":390,"theme":"dark","problems":[{"kind":"scroll","detail":"page is 420px wide"}]},
{"path":"/","width":1300,"theme":"light","problems":[]}]}`}
	v := &verifier{CacheDir: t.TempDir(), RunID: "Run1", docker: fd.run}
	found, err := v.browserCheck(context.Background(), startPlan(t))
	require.NoError(t, err)
	assert.Equal(t, []string{"/today scroll: page is 420px wide [390 light, 390 dark]"}, found, "one line per finding, the views listed")
	require.Len(t, v.Shots, 1)

	all := strings.Join(fd.called(), "\n")
	assert.Contains(t, all, "network create --internal --subnet 10.")
	assert.Contains(t, all, "--network-alias app")
	assert.Contains(t, all, "--entrypoint sh iamhero/verify-go:2 -c go run ./cmd/hub")
	assert.Contains(t, all, "-base http://app:3000 -pages /,/today -ready /")
	last := fd.called()[len(fd.called())-2:]
	assert.True(t, strings.HasPrefix(last[0], "rm -f iamhero-check-"), "the app is removed")
	assert.True(t, strings.HasPrefix(last[1], "network rm iamhero-check-"), "and its network")
	for _, c := range fd.called() {
		assert.NotContains(t, c, "-p ", "no published ports")
	}
}

func TestBrowserCheck_AppNeverAnswered(t *testing.T) {
	fd := &fakeDocker{code: 1, result: `{"pass":false,"views":[{"path":"(start)","problems":[{"kind":"start","detail":"the app did not answer"}]}]}`}
	v := &verifier{CacheDir: t.TempDir(), docker: fd.run}
	found, err := v.browserCheck(context.Background(), startPlan(t))
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Contains(t, found[0], "(start) start: the app did not answer")
	assert.Contains(t, found[1], "app output", "the agent sees the app's log")
	assert.Contains(t, found[1], "only on localhost")
}

func TestBrowserCheck_CheckerCrashIsTheRunners(t *testing.T) {
	fd := &fakeDocker{code: 2}
	v := &verifier{CacheDir: t.TempDir(), docker: fd.run}
	_, err := v.browserCheck(context.Background(), startPlan(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not run")
}

func TestVerifier_BrowserOnlyAfterGreenCommands(t *testing.T) {
	fd := &fakeDocker{code: 1, result: `{"views":[{"path":"/","width":390,"theme":"light","problems":[{"kind":"target","detail":"button 20x20"}]}]}`}
	p := startPlan(t)
	p.Where, p.Commands = WhereContainer, []string{"go build ./..."}
	red := &verifier{CacheDir: t.TempDir(), docker: fd.run, exec: func(context.Context, *VerifyPlan, string) (string, int, error) { return "boom", 1, nil }}
	res, err := red.run(context.Background(), p)
	require.NoError(t, err)
	assert.False(t, res.Pass)
	assert.Empty(t, fd.called(), "no browser check on a red build")

	green := &verifier{CacheDir: t.TempDir(), docker: fd.run, exec: func(context.Context, *VerifyPlan, string) (string, int, error) { return "", 0, nil }}
	res, err = green.run(context.Background(), p)
	require.NoError(t, err)
	assert.False(t, res.Pass)
	assert.Equal(t, 1, res.Errors)
	assert.Contains(t, res.Report, "browser check of the running app")
	assert.Contains(t, res.Report, "/ target: button 20x20")
}

func TestBrowserCheck_AppExitsStopsTheCheck(t *testing.T) {
	fd := &fakeDocker{appExit: "3", removed: make(chan struct{})}
	v := &verifier{CacheDir: t.TempDir(), docker: fd.run}
	found, err := v.browserCheck(context.Background(), startPlan(t))
	require.NoError(t, err, "the app's exit is the agent's finding, not the runner's error")
	require.Len(t, found, 2)
	assert.Equal(t, "(start) the app exited with code 3 before the check finished", found[0])
	assert.Contains(t, found[1], "only on localhost")
}

func TestBrowserCheck_AppEndedForWantOfMemory(t *testing.T) {
	fd := &fakeDocker{appExit: "137", noMemory: true, removed: make(chan struct{})}
	v := &verifier{CacheDir: t.TempDir(), docker: fd.run}
	found, err := v.browserCheck(context.Background(), startPlan(t))
	require.NoError(t, err)
	assert.Contains(t, found[0], "because memory ran out")
	started := 0
	for _, c := range fd.called() {
		if strings.HasPrefix(c, "run ") && strings.Contains(c, "--name") {
			started++
			assert.Contains(t, c, "--oom-score-adj 500")
		}
	}
	assert.Positive(t, started)
}

// HERO-306: a login block reaches the browser image as -login-post.
func TestBrowserCheck_LoginIsPassedOn(t *testing.T) {
	fd := &fakeDocker{code: 0, result: `{"pass":true,"views":[]}`}
	v := &verifier{CacheDir: t.TempDir(), RunID: "Run2", docker: fd.run}
	p := startPlan(t)
	p.Browser.Login = &BrowserLogin{Post: "/demo"}
	_, err := v.browserCheck(context.Background(), p)
	require.NoError(t, err)
	assert.Contains(t, strings.Join(fd.called(), "\n"), "-out /out -login-post /demo")
	assert.Regexp(t, `(?m)^rm -f iamhero-check-run2-\S+-browser$`, strings.Join(fd.called(), "\n"), "the browser container is removed by name on every exit")
}
