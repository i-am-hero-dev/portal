package runnercli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/gitsha"
)

func checkTestJob(j *proto.TestJob) error {
	limit := time.Duration(j.LimitSeconds) * time.Second
	if !runIDRe.MatchString(j.ID) || !validRepoName(j.Repo) || !gitsha.Full(j.SHA) || strings.TrimSpace(j.Command) == "" || limit <= 0 || limit > proto.MaxTestTime {
		return errors.New("bad test job: it needs a repo, a full commit hash, a command and a time limit")
	}
	return nil
}

// testExitSlow is the exit code of a command stopped at its time limit, as of
// timeout(1).
const testExitSlow = 124

// runTestCommand runs command in dir, below a testshell that stays until the end of the
// attempt. slow: the command was stopped at the limit.
func runTestCommand(ctx context.Context, a *testAttempt, dir, command string, limit time.Duration, out *logEnd) (code int, slow bool, err error) {
	defer out.finish()
	sh, err := startTestShell(ctx, a, dir, command, out)
	if err != nil {
		return -1, false, fmt.Errorf("start the tests: %w", err)
	}
	timed, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	select {
	case <-sh.ended:
	case <-timed.Done():
		select {
		case <-sh.ended: // both at once: it has its result
		default:
			slow = true
		}
		stop, stopped := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stopped()
		if kerr := a.procs.kill(stop); kerr != nil {
			a.log.Warn("stop the tests", zap.Error(kerr)) // the end of the attempt tries again
		}
	}
	sh.readRest(a.log)
	switch {
	case ctx.Err() != nil:
		return -1, false, ctx.Err()
	case slow: // not asked of timed: a child that holds the output lets the limit pass later
		return testExitSlow, true, nil
	case sh.err != nil:
		return -1, false, fmt.Errorf("run the tests: %w", sh.err)
	}
	return sh.code, false, nil
}

// testEnvNames are the variables a test command gets. The rest stays out: the
// runner's own environment may hold keys, and what a test prints goes to the hub.
var testEnvNames = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true, "LANG": true, "TMPDIR": true, "XDG_RUNTIME_DIR": true,
	"DOCKER_CONFIG": true, // DOCKER_HOST is the attempt's own socket
	"GOPATH":        true, "GOCACHE": true, "GOMODCACHE": true, "GOFLAGS": true, "GOPROXY": true, "GOTOOLCHAIN": true, "GOMAXPROCS": true,
}

func testEnv(env []string) []string {
	out := []string{"CI=true"}
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); testEnvNames[name] || strings.HasPrefix(name, "LC_") {
			out = append(out, kv)
		}
	}
	return out
}
