package runnercli

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
)

// The memory a run's box really used. The box limit and the runner's
// free-memory threshold were guesses; logging the peak of every run gives
// the numbers to set them from. Docker only: an Apple VM holds its whole
// limit from the start, so there is nothing to measure there.
const memPeakEvery = 5 * time.Second

// memSampler asks Docker for the box's memory; tests replace it.
type memSampler func(ctx context.Context, sandbox string) (bytes int64, ok bool)

// dockerBoxMem reads the agent container's current memory use through
// `docker stats`. The container is found by the labels the sandbox library
// puts on it, so its generated name does not matter.
func dockerBoxMem(ctx context.Context, sandbox string) (int64, bool) {
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// #nosec G204 -- sandbox is agentName(run id), hex only.
	id, err := exec.CommandContext(sctx, "docker", "ps", "-q",
		"--filter", "label=cag.sandbox="+sandbox, "--filter", "label=cag.role=agent").Output()
	if err != nil || strings.TrimSpace(string(id)) == "" {
		return 0, false
	}
	// #nosec G204 -- id comes from docker ps above.
	out, err := exec.CommandContext(sctx, "docker", "stats", "--no-stream", "--format", "{{.MemUsage}}",
		strings.Fields(string(id))[0]).Output()
	if err != nil {
		return 0, false
	}
	return parseMemUsage(string(out))
}

// parseMemUsage reads the used part of docker's "1.476GiB / 2.93GiB".
func parseMemUsage(s string) (int64, bool) {
	used, _, _ := strings.Cut(strings.TrimSpace(s), "/")
	used = strings.TrimSpace(used)
	for _, u := range []struct {
		suffix string
		mul    float64
	}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"kB", 1e3}, {"MB", 1e6}, {"GB", 1e9}, {"B", 1}} {
		if num, ok := strings.CutSuffix(used, u.suffix); ok {
			f, err := strconv.ParseFloat(num, 64)
			if err != nil {
				return 0, false
			}
			return int64(f * u.mul), true
		}
	}
	return 0, false
}

// watchMemPeak samples the box until done closes, then logs the peak with
// the task so the runner log answers "how much does a run need".
func (a *AgentRun) watchMemPeak(done <-chan struct{}, sample memSampler) {
	a.watchMemPeakEvery(done, sample, memPeakEvery)
}

// watchMemPeakEvery is watchMemPeak with the sampling interval as a
// parameter, so a test does not wait seconds.
func (a *AgentRun) watchMemPeakEvery(done <-chan struct{}, sample memSampler, every time.Duration) {
	if a.Runtime != SandboxDocker || a.Log == nil || sample == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var peak int64
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-done:
			if peak > 0 {
				a.Log.Info("agent box memory", zap.String("task", a.Run.TaskKey), zap.String("run", a.Run.ID),
					zap.Int64("peakMB", peak>>20))
				a.Local.Write("-- box memory peak: " + strconv.FormatInt(peak>>20, 10) + " MB\n")
			}
			return
		case <-t.C:
			if b, ok := sample(ctx, agentName(a.Run.ID)); ok && b > peak {
				peak = b
			}
		}
	}
}
