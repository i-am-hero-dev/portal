package runnercli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/tggo/claude-agent-go/transport"
)

// Test services of an auto run (HERO-203). The recipe's setup starts them
// on the host's address on the Apple container network (IAMHERO_VM_HOST)
// and lists them, one "name=host:port" per line, in the file named by
// IAMHERO_FORWARDS. The runner turns each line into a TCP forward through
// the run's gateway: the agent reaches it at SANDBOX_FWD_<NAME>, and has
// no other way to the host.

// forwardsFile is where setup lists the services: next to the recipe
// snapshots, outside every folder the agent can write.
func (l *Loop) forwardsFile(runID string) string {
	return filepath.Join(l.recipesDir(runID), "forwards")
}

// maxForwards is how many test services one run may expose to the agent.
const maxForwards = 10

var forwardLine = regexp.MustCompile(`^([a-z0-9-]{1,36})=([0-9.]+):([0-9]{1,5})$`)

// readForwards parses the forwards file; a missing file means none. Only
// targets on vmHost are accepted: setup may expose test services, not open
// a way to anything else.
func readForwards(path, vmHost string) ([]transport.TCPForward, error) {
	f, err := os.Open(path) //nolint:gosec // our own run folder
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read-only
	var out []transport.TCPForward
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := forwardLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("forwards: %q is not name=host:port", line)
		}
		if m[2] != vmHost {
			return nil, fmt.Errorf("forwards: %s goes to %s, only %s (the host on the container network) is allowed", m[1], m[2], vmHost)
		}
		port, _ := strconv.Atoi(m[3]) //nolint:errcheck // the regexp allows digits only
		// Only unprivileged ports a test service gets from Docker: a low
		// port could forward the host's SSH or SMB (HERO-203 review).
		if port < 1024 || port > 65535 {
			return nil, fmt.Errorf("forwards: %s: port %d is outside 1024-65535", m[1], port)
		}
		if seen[m[1]] || seen[m[3]] {
			continue // the same service listed twice (a re-run setup): keep the first
		}
		seen[m[1]], seen[m[3]] = true, true
		if len(out) == maxForwards {
			return nil, fmt.Errorf("forwards: more than %d services", maxForwards)
		}
		out = append(out, transport.TCPForward{Name: m[1], Port: port, Target: net.JoinHostPort(m[2], m[3])})
	}
	return out, sc.Err()
}

// vmHostIP is the host's address on Apple container's default network
// (its vmnet bridge), where the gateway reaches host services.
func vmHostIP(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "container", "network", "inspect", "default").Output()
	if err != nil {
		return "", fmt.Errorf("container network inspect default: %w", err)
	}
	var v []struct {
		Status struct {
			Gateway string `json:"ipv4Gateway"`
		} `json:"status"`
	}
	if err := json.Unmarshal(out, &v); err != nil || len(v) != 1 || net.ParseIP(v[0].Status.Gateway) == nil {
		return "", fmt.Errorf("container network inspect default: no gateway address in %s", strings.TrimSpace(string(out)))
	}
	return v[0].Status.Gateway, nil
}

// agentForwards are the forwards setup listed for this run (none without a
// recipe or a container network).
func (l *Loop) agentForwards(ctx context.Context, runID string, rcs []*Recipe) ([]transport.TCPForward, error) {
	if len(rcs) == 0 {
		return nil, nil
	}
	host, err := l.vmHost(ctx)
	if err != nil {
		return nil, nil //nolint:nilerr // no container network: no forwards, the hooks got no address either
	}
	return readForwards(l.forwardsFile(runID), host)
}

// servicesNote tells the agent where the recipe's test services are.
func servicesNote(fs []transport.TCPForward) string {
	if len(fs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nTest services started for this run (reach them only at these addresses):")
	for _, f := range fs {
		b.WriteString("\n- " + f.Name + ": $" + transport.ForwardEnv(f.Name))
	}
	return b.String()
}
