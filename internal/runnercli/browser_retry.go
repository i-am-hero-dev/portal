package runnercli

import (
	"context"
	"strings"
	"time"
)

// killedCode is what docker run reports for a container ended by SIGKILL:
// the kernel's OOM killer (the browser's 2g cap, or the Docker VM running
// out of memory) or a removal from outside.
const killedCode = 137

// checkOOMScore is the OOM score of what can be run again: the verify commands,
// the containers of a browser check and the warm-up of the Go cache. When the
// machine of Docker has no memory left, the kernel then ends one of these and
// not an agent (score 0) that shares it.
const checkOOMScore = "500"

// runBrowser runs the browser container and, when it was killed (137), says
// whether Docker saw an out-of-memory kill and tries once more. A killed
// browser leaves no output and no result, and failing the whole run on it
// threw away a green verify: half of the live runs of a task were lost that
// way while the same check by hand passed. The container runs without --rm
// so that its OOMKilled flag can still be read; it is removed here before
// the retry and by the caller's cleanup at the end.
func (v *verifier) runBrowser(ctx context.Context, name string, args []string) (string, int, error) { //nolint:gocritic // output, exit code, error
	res, code, err := v.dockerRun(ctx, args...)
	for try := 1; err == nil && code == killedCode && try <= 1; try++ {
		oom, _, _ := v.dockerRun(ctx, "inspect", "-f", "{{.State.OOMKilled}}", name)
		v.say("── browser check was killed (exit 137, out of memory: %s); trying once more\n", strings.TrimSpace(orUnknown(oom)))
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		_, _, _ = v.dockerRun(rctx, "rm", "-f", name)
		cancel()
		res, code, err = v.dockerRun(ctx, args...)
	}
	return res, code, err
}

func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "unknown"
	}
	return s
}

// ifNoMemory adds to a finding that the container was ended for want of memory,
// "" when it was not: the app under check may have done nothing wrong.
func (v *verifier) ifNoMemory(ctx context.Context, container string) string {
	out, code, err := v.dockerRun(ctx, "inspect", "-f", "{{.State.OOMKilled}}", container)
	if err != nil || code != 0 || strings.TrimSpace(out) != "true" {
		return ""
	}
	return ": it was ended because memory ran out, its own limit or that of all containers together. Run the check again before you change the app"
}
