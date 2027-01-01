package runnercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"

	"iamhero.dev/internal/usagelimit"
)

// errEndpointAway is the reason of a run whose box cannot reach the model.
var errEndpointAway = errors.New("the model endpoint does not answer from the sandbox")

const (
	// reachFor covers two tries of 10 s, which is how long the gateway of a box
	// waits too, and the starts of the containers that try, slow on a busy machine.
	reachFor   = 90 * time.Second
	reachTries = 2
)

// Set by TestMain only: an endpoint of a test is on this machine, and stays away.
var (
	// reachConnect is how many seconds one try waits for an answer.
	reachConnect = 10
	// reachPause lets an endpoint that restarts come back.
	reachPause = 5 * time.Second
)

// connects tries a connection to $1 port $2 for $3 seconds and says how it went. The
// agent's image has bash, a small one has nc.
const connects = `if command -v bash >/dev/null; then
  timeout "$3" bash -c 'exec 3<>"/dev/tcp/$0/$1"' "$1" "$2" 2>/dev/null
elif command -v nc >/dev/null; then
  nc -z -w "$3" "$1" "$2" 2>/dev/null
else
  exit 1
fi && echo reached || echo away`

// checkEndpointReach connects to the model endpoint (host:port) from a
// container on Docker's default network: the gateway of every box goes out
// there. It returns errEndpointAway only when the connection failed; when it
// could not be tried, the agent is started and shows what is wrong.
func checkEndpointReach(ctx context.Context, docker dockerFunc, endpoint, image string, log *zap.Logger) error {
	return tryEndpoint(ctx, docker, endpoint, image, reachPause, log)
}

func tryEndpoint(ctx context.Context, docker dockerFunc, endpoint, image string, pause time.Duration, log *zap.Logger) error {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return nil //nolint:nilerr // see above
	}
	ctx, cancel := context.WithTimeout(ctx, reachFor)
	defer cancel()
	for i := range reachTries {
		if i > 0 {
			sleepCtx(ctx, pause)
		}
		out, code, err := docker(ctx, "run", "--rm", "--network", "bridge",
			"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges:true", "--memory", "128m", "--pids-limit", "64",
			"--entrypoint", "sh", image, "-c", connects, "sh", host, port, strconv.Itoa(reachConnect))
		switch said := strings.TrimSpace(out); {
		case err == nil && code == 0 && said == "reached":
			return nil
		case err != nil || code != 0 || said != "away":
			log.Warn("could not try the model endpoint from a container", zap.Int("code", code), zap.String("output", tail(out, 300)), zap.Error(err))
			return nil
		}
	}
	return errEndpointAway
}

// endpointOf is the host:port of the model endpoint of a box.
func endpointOf(d *transport.DockerSandbox) string {
	for i := range d.Routes {
		if d.Routes[i].Name == "anthropic" {
			return hostPort(d.Routes[i].Upstream)
		}
	}
	return ""
}

// readyBox makes the box's network once the endpoint answers.
func readyBox(ctx context.Context, docker dockerFunc, d *transport.DockerSandbox, log *zap.Logger) error {
	if err := checkEndpointReach(ctx, docker, endpointOf(d), d.Sandbox.Image, log); err != nil {
		return err
	}
	return createSandboxNetwork(ctx, docker, d)
}

// endpointNote is where the address of a hosted session's endpoint is written
// down for failedReason, also of a later runner process.
func endpointNote(data, run string) string { return filepath.Join(keeperBase(data, run), "endpoint") }

func (p *keeperPool) dockerRunner() dockerFunc {
	if p == nil || p.docker == nil {
		return dockerCLI
	}
	return p.docker
}

// openBox does that for a hosted session, before its agent starts. The gateway
// is left to the library, which starts it with the agent: a new one here would
// cut off an agent that still runs when a person presses Retry.
func (l *Loop) openBox(ctx context.Context, cfg *client.SessionConfig) error {
	d, ok := cfg.Transport.(transport.DockerSandbox)
	if !ok {
		return nil
	}
	return readyBox(ctx, l.keepers.dockerRunner(), &d, l.Log)
}

// failedReason is why a session's agent failed. An endpoint that went out of
// reach shows in the agent only as an exit code. The box is gone by now.
func (p *keeperPool) failedReason(ctx context.Context, f *followed, said string) string {
	if f.isStopping() {
		return said
	}
	endpoint, err := os.ReadFile(endpointNote(p.data, f.run))
	if err != nil {
		return said // not in Docker, or started by an older runner
	}
	image := AgentImage
	if p.ws != nil && p.ws.Cfg != nil {
		image = cmp.Or(p.ws.Cfg.agentImage, image)
	}
	if err = checkEndpointReach(ctx, p.dockerRunner(), string(endpoint), image, p.log); err != nil {
		return err.Error() + " (" + said + ")"
	}
	return said
}

// failedReason is the same for the agent of an auto run.
func (a *AgentRun) failedReason(ctx context.Context, box agentBox, failed error) error {
	d, ok := box.(transport.DockerSandbox)
	if !ok || failed == nil || ctx.Err() != nil {
		return failed
	}
	if err := checkEndpointReach(ctx, dockerCLI, endpointOf(&d), d.Sandbox.Image, cmp.Or(a.Log, zap.NewNop())); err != nil {
		return fmt.Errorf("%w (%w)", err, failed)
	}
	return failed
}

// noteAway passes the end of an agent on. away returns errEndpointAway, with
// what the agent said, or the *usagelimit.Stop, when that was why it ended.
func noteAway(done <-chan error) (out <-chan error, away func() error) {
	var why error
	ch := make(chan error, 1)
	go func() {
		err := <-done
		var limit *usagelimit.Stop
		if errors.Is(err, errEndpointAway) || errors.As(err, &limit) {
			why = err
		}
		ch <- err
	}()
	return ch, func() error { return why } // to be asked after out gave its error
}

// brokenOff is the reason of an auto run that an error ended after its start.
func brokenOff(err error) string {
	var limit *usagelimit.Stop
	if errors.As(err, &limit) {
		return trimReason(limit.Error())
	}
	if text := err.Error(); errors.Is(err, errEndpointAway) {
		return trimReason(text[max(0, strings.Index(text, errEndpointAway.Error())):]) // without the step's name
	}
	return trimReason("verify could not run: " + err.Error())
}

// agentBroke is the result of an agent step that ended with an error.
func agentBroke(err error) string {
	var limit *usagelimit.Stop
	if errors.As(err, &limit) {
		return "usage limit"
	}
	if errors.Is(err, errEndpointAway) {
		return "model endpoint away"
	}
	return "could not start"
}
