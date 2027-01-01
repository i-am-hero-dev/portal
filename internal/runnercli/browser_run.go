package runnercli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The browser check (HERO-303) runs on Docker, not on Apple container: an
// Apple --internal network is host-only, so the app (the agent's code) could
// reach services on the runner's host, while a Docker internal network has
// no route out at all (checked on Studio, HERO-303 step 3). The app runs
// in the repo's verify image (start:) or as the repo's compose project
// (compose:, under composeOverride); the standard browser image joins the
// same internal network, waits for the app and checks the pages.

// appAlias is the app's name on the check network in start mode.
const appAlias = "app"

var nameSafeRe = regexp.MustCompile(`[^a-z0-9-]+`)

// browserCheck runs the browser check of one plan. It returns the findings
// for the agent (empty = clean); an error is the runner's (no Docker, no
// image, the browser image crashed), never the agent's.
func (v *verifier) browserCheck(ctx context.Context, p *VerifyPlan) ([]string, error) {
	b := p.Browser
	ctx, cancel := context.WithTimeout(ctx, b.Timeout)
	defer cancel()
	name := "iamhero-check-" + strings.Trim(nameSafeRe.ReplaceAllString(strings.ToLower(v.RunID+"-"+filepath.Base(p.Folder)), "-"), "-")
	out := filepath.Join(v.CacheDir, "browser", filepath.Base(p.Folder))
	if err := os.RemoveAll(out); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(out, 0o750); err != nil {
		return nil, err
	}
	v.say("── browser check %s: %s\n", filepath.Base(p.Folder), browserHow(b))
	mocks, err := v.prepareMocks(ctx, p, name)
	if err != nil {
		return nil, err
	}
	if mocks != nil {
		defer func() { _ = os.RemoveAll(mocks.Dir) }() //nolint:gosec // G703: a folder of the runner's own cache
	}
	up, err := v.bringUp(ctx, p, name, mocks)
	defer up.cleanup()
	var sf *startFailed
	if errors.As(err, &sf) {
		return []string{"(start) " + sf.Error()}, nil
	}
	if err != nil {
		return nil, err
	}
	browserName := name + "-browser"
	// Cancelling the run kills only the docker client; the container lives on
	// in the daemon (and keeps the network busy), so remove it by name. This
	// defer runs before up.cleanup, which removes the network.
	defer func() {
		rctx, rcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer rcancel()
		_, _, _ = v.dockerRun(rctx, "rm", "-f", browserName)
	}()
	args := []string{
		"run", "--name", browserName, "--network", up.network, "--memory", "2g", "--oom-score-adj", checkOOMScore,
		"-v", out + ":/out", BrowserImage,
		"-base", "http://" + up.host + ":" + strconv.Itoa(b.Port), "-pages", strings.Join(b.Pages, ","),
		"-ready", b.Ready, "-wait", (b.Timeout / 2).String(), "-out", "/out",
	}
	if b.Login != nil {
		args = append(args, "-login-post", b.Login.Post)
	}
	// An app that exits stops the check at once instead of after the whole
	// ready wait: its exit code and log are the finding.
	exited := v.watchApp(ctx, up.watch, browserName)
	res, code, err := v.runBrowser(ctx, browserName, args)
	if c, ok := exited(); ok {
		return withLogs([]string{"(start) the app exited with code " + c + " before the check finished" + v.ifNoMemory(ctx, up.watch)}, up.logs), nil
	}
	v.say("$ browsercheck %s\n%s[exit %d]\n", strings.Join(b.Pages, " "), tail(res, 4000), code)
	if err != nil {
		return nil, fmt.Errorf("browser check: %w", err)
	}
	if code != 0 && code != 1 {
		return nil, fmt.Errorf("browser check could not run (exit %d): %s", code, strings.TrimSpace(tail(res, 500)))
	}
	found, err := readFindings(filepath.Join(out, "result.json"))
	if err != nil {
		return nil, err
	}
	v.Shots = append(v.Shots, shotsIn(out)...)
	found = append(found, v.unmatched(ctx, mocks, b.Mocks)...)
	if len(found) > 0 && strings.HasPrefix(found[0], "(start)") {
		found = withLogs(found, up.logs)
	}
	return found, nil
}

// withLogs adds the tail of the app's output to a start finding.
func withLogs(found []string, logs func() string) []string {
	if l := logs(); l != "" {
		found = append(found, "app output (last lines):\n"+tail(l, 3000))
	}
	return found
}

// watchApp waits on the app's container in the background; when it exits
// first, the browser container is removed (its run then returns). The
// returned func, called after the browser run, stops the watch and tells
// whether the app had exited, with its exit code.
func (v *verifier) watchApp(ctx context.Context, container, browserName string) func() (string, bool) {
	if container == "" {
		return func() (string, bool) { return "", false }
	}
	wctx, cancel := context.WithCancel(ctx)
	ch := make(chan string, 1)
	go func() { //nolint:gosec // G118: the removal below outlives wctx on purpose
		out, code, err := v.dockerRun(wctx, "wait", container)
		if err != nil || code != 0 || wctx.Err() != nil {
			return
		}
		ch <- strings.TrimSpace(out)
		rctx, rcancel := context.WithTimeout(context.Background(), 30*time.Second) //nolint:gosec // G118: wctx is cancelled when the check returns
		defer rcancel()
		_, _, _ = v.dockerRun(rctx, "rm", "-f", browserName)
	}()
	return func() (string, bool) {
		cancel()
		select {
		case c := <-ch:
			return c, true
		default:
			return "", false
		}
	}
}

func browserHow(b *BrowserSpec) string {
	if b.Compose != "" {
		return "compose " + b.Compose + ", service " + b.Service
	}
	return "start: " + b.Start
}

// appUp is a running app under check: its network, its host name on it,
// the container to watch for an early exit ("" = none), a func for its log
// and the cleanup (always safe to call, also after a failed start).
type appUp struct {
	network, host, watch string
	logs                 func() string
	cleanup              func()
}

func noApp() appUp { return appUp{logs: func() string { return "" }, cleanup: func() {}} }

// bringUp starts the app in start mode, or the compose project.
func (v *verifier) bringUp(ctx context.Context, p *VerifyPlan, name string, mocks *checkMocks) (appUp, error) {
	if p.Browser.Compose != "" {
		return v.composeUp(ctx, p, name, mocks)
	}
	up := noApp()
	up.network, up.host, up.watch = name, appAlias, name
	up.cleanup = func() {
		cctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _, _ = v.dockerRun(cctx, "rm", "-f", name)
		if mocks != nil {
			_, _, _ = v.dockerRun(cctx, "rm", "-f", mocks.Container)
		}
		_, _, _ = v.dockerRun(cctx, "network", "rm", name)
	}
	if err := createNetwork(ctx, v.dockerRun, name, addressesToAvoid(ctx, v.Avoid...)); err != nil {
		return up, err
	}
	args := []string{
		"run", "-d", "--name", name, "--network", name, "--network-alias", appAlias, "--init",
		"--oom-score-adj", checkOOMScore, "--memory", strings.ToLower(p.Browser.Memory), "-u", strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()),
		"-v", p.Folder + ":/work", "-v", v.cacheFor(p) + ":/cache/go-build", "-w", "/work",
		"-e", "GOCACHE=/cache/go-build", "-e", "GOFLAGS=-buildvcs=false", "-e", "GOPROXY=off", "-e", "HOME=/tmp",
	}
	if v.ModCache != "" {
		args = append(args, "-v", v.ModCache+":/go/pkg/mod:ro", "-e", "GOMODCACHE=/go/pkg/mod")
	}
	if mocks != nil {
		if out, code, err := v.dockerRun(ctx, mocks.runArgs(name)...); err != nil || code != 0 {
			return up, fmt.Errorf("start mockapot: %v %s", err, tail(out, 300))
		}
		for _, kv := range mocksEnv("localhost,127.0.0.1," + appAlias + "," + mocksAlias) {
			args = append(args, "-e", kv)
		}
		args = append(args, "-v", mocks.Dir+"/ca/ca.pem:"+mocksCAPath+":ro")
	}
	// --entrypoint: an image may have its own (the browser image does);
	// start: is a shell command, as the verify commands are.
	args = append(args, "--entrypoint", "sh", p.Image, "-c", p.Browser.Start)
	if err := os.MkdirAll(v.cacheFor(p), 0o700); err != nil {
		return up, err
	}
	if out, code, err := v.dockerRun(ctx, args...); err != nil || code != 0 {
		return up, fmt.Errorf("start the app (image %s on Docker?): %v %s", p.Image, err, tail(out, 300))
	}
	up.logs = v.logsOf("logs", "--tail", "60", name)
	return up, nil
}

// logsOf reads a container's log with its own short timeout: it is called
// after the check, when the check's context may be over.
func (v *verifier) logsOf(args ...string) func() string {
	return func() string {
		lctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) //nolint:gosec // G118: after the check's context
		defer cancel()
		out, _, _ := v.dockerRun(lctx, args...)
		return out
	}
}

// dockerRun runs docker with args; output, exit code, and an error only
// when docker could not run at all. Tests swap v.docker.
func (v *verifier) dockerRun(ctx context.Context, args ...string) (string, int, error) { //nolint:gocritic // output, exit code, error
	if v.docker != nil {
		return v.docker(ctx, args...)
	}
	return dockerCLI(ctx, args...)
}

func dockerCLI(ctx context.Context, args ...string) (string, int, error) { //nolint:gocritic // as dockerRun
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // fixed binary, args built by the runner
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return buf.String(), 0, nil
	case ctx.Err() != nil:
		return buf.String(), 0, fmt.Errorf("stopped: %w", ctx.Err())
	case errors.As(err, &ee):
		return buf.String(), ee.ExitCode(), nil
	}
	return buf.String(), 0, err
}
