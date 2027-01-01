package runnercli

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// onMac: only a Mac is kept from sleep.
const onMac = runtime.GOOS == "darwin"

// stayAwake keeps the machine from sleep while a run works and returns
// what lets it sleep again. A Mac with a short sleep timer went into deep
// idle in the middle of a run: the runner stopped its heartbeat, and the hub
// failed the run as "the runner stopped answering". caffeinate -i holds
// off idle sleep only, and only on a Mac that is fully awake: one that woke for
// a moment by itself, took a run and got -i went back to sleep within a minute. -s
// holds off that sleep too, on mains power. The display may still turn off. -w
// ties both to the runner's process, so a crashed runner never leaves the Mac
// awake for good. Other systems (the Linux runners are servers) need nothing.
func stayAwake(log *zap.Logger) func() { return caffeinate(log, "-i", "-s") }

func caffeinate(log *zap.Logger, holds ...string) func() {
	if !onMac {
		return func() {}
	}
	cmd := caffeinateCmd(context.Background(), holds...)
	if err := cmd.Start(); err != nil {
		log.Warn("keep the machine awake", zap.Error(err))
		return func() {}
	}
	return func() {
		if err := cmd.Process.Kill(); err != nil {
			log.Debug("stop caffeinate", zap.Error(err))
		}
		if err := cmd.Wait(); err != nil {
			log.Debug("caffeinate exited", zap.Error(err))
		}
	}
}

// caffeinateCmd holds off sleep until it is killed, ctx ends or this process is gone.
func caffeinateCmd(ctx context.Context, holds ...string) *exec.Cmd {
	// #nosec G204 -- fixed binary, the arguments are ours and our own pid.
	return exec.CommandContext(ctx, "/usr/bin/caffeinate", append(holds, "-w", strconv.Itoa(os.Getpid()))...)
}

// runAwake keeps the machine awake for one run while the hub hears of it. A run
// without an answer for so long that the hub has failed it lets the machine
// sleep: a hands-on run may wait for its owner for days. The next answer keeps
// it awake again.
type runAwake struct {
	hold   func() func()
	giveUp time.Duration

	mu      sync.Mutex
	release func() // nil = the machine may sleep
	last    time.Time
	over    bool
}

func (l *Loop) newRunAwake(log *zap.Logger) *runAwake {
	hold := l.awake
	if hold == nil {
		hold = stayAwake
	}
	a := &runAwake{hold: func() func() { return hold(log) }, giveUp: cmp.Or(l.giveUp, model.ReadoptionTimeout)}
	a.heard(true)
	return a
}

// heard is told of every report of the run: whether the hub answered it.
func (a *runAwake) heard(answered bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.over:
	case answered:
		a.last = utc.Now()
		if a.release == nil {
			a.release = a.hold()
		}
	case a.release != nil && utc.Now().Sub(a.last) >= a.giveUp:
		a.release()
		a.release = nil
	}
}

// end lets the machine sleep: the run is over.
func (a *runAwake) end() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.over = true
	if a.release != nil {
		a.release()
		a.release = nil
	}
}
