package runnercli

import (
	"context"
	"net"
	"os/exec"
	"time"

	"go.uber.org/zap"
)

// The test services of an agent run (setup.sh) listen on the host's address
// on the Apple container network (vmHostIP, the vmnet bridge). macOS brings
// that bridge up only while some container runs, and setup runs before the
// agent's VM starts: with no container running, Docker cannot bind the
// address and publishes no port at all (`docker compose port` prints ":0"),
// so the run failed with `forwards: "mongo=:0"`. It used to work only while
// a forgotten VM happened to hold the bridge. So before setup the runner
// starts a small keeper container when the address is missing and stops it
// when the run ends.
const (
	netKeeperMemory = "256M"
	netKeeperWait   = 15 * time.Second
)

// keepVMNet makes sure ip is on a host interface for the run and returns
// what stops the keeper (a no-op when none was needed). Failures are logged:
// setup then fails with its own message about the unpublished port.
func (l *Loop) keepVMNet(ctx context.Context, runID, ip string, log *zap.Logger) func() {
	if l.VMHost != nil || hostHasIP(ip) {
		return func() {} // tests fake the network; or the bridge is up already
	}
	name := "iamhero-net-" + runID
	// #nosec G204 -- runID is a hub ObjectID (hex), AgentImage a constant.
	out, err := exec.CommandContext(ctx, "container", "run", "-d", "--rm", "--name", name,
		"--memory", netKeeperMemory, "--entrypoint", "sleep", AgentImage, "86400").CombinedOutput()
	if err != nil {
		log.Warn("start the container network keeper", zap.Error(err), zap.ByteString("output", out))
		return func() {}
	}
	deadline := time.Now().Add(netKeeperWait)
	for !hostHasIP(ip) && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if !hostHasIP(ip) {
		log.Warn("container network address still missing after the keeper started", zap.String("ip", ip))
	}
	return func() {
		sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// #nosec G204 -- name is built from the run's hex ObjectID.
		if out, err := exec.CommandContext(sctx, "container", "stop", name).CombinedOutput(); err != nil {
			log.Warn("stop the container network keeper", zap.Error(err), zap.ByteString("output", out))
		}
	}
}

// hostHasIP reports whether ip is assigned to one of this machine's
// interfaces.
func hostHasIP(ip string) bool {
	want := net.ParseIP(ip)
	addrs, err := net.InterfaceAddrs()
	if want == nil || err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(want) {
			return true
		}
	}
	return false
}
