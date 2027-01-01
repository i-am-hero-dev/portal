package runnercli

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/i-am-hero-dev/agents/transport"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

func TestFreeRange(t *testing.T) {
	// All but one /24 are taken.
	last := netip.MustParsePrefix("10.239.255.0/24")
	var avoid []netip.Prefix
	for p := sandboxRanges; p.Bits() < 24; {
		low := netip.PrefixFrom(p.Addr(), p.Bits()+1)
		a := p.Addr().As4()
		n := uint32(a[1])<<16 | uint32(a[2])<<8 | 1<<(31-p.Bits())
		high := netip.PrefixFrom(netip.AddrFrom4([4]byte{a[0], byte(n >> 16), byte(n >> 8), 0}), p.Bits()+1)
		avoid = append(avoid, low)
		p = high
	}
	got, err := freeRange(avoid)
	require.NoError(t, err)
	require.Equal(t, last, got)

	_, err = freeRange([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	require.ErrorContains(t, err, "every range")
}

func TestAddressesToAvoid(t *testing.T) {
	got := addressesToAvoid(t.Context(), "https://10.230.1.2:8443/v1", "10.230.4.5:443", "10.230.1.2", "")
	require.Contains(t, got, netip.MustParsePrefix("10.230.1.2/32"))
	require.Contains(t, got, netip.MustParsePrefix("10.230.4.5/32"))
	require.Contains(t, got, netip.MustParsePrefix("127.0.0.0/8"), "the networks of this machine")
}

func TestCreateNetwork(t *testing.T) {
	var calls []string
	answers := []string{"Pool overlaps with other one on this address space", ""}
	docker := func(_ context.Context, args ...string) (string, int, error) {
		calls = append(calls, strings.Join(args, " "))
		out := answers[len(calls)-1]
		if out != "" {
			return out, 1, nil
		}
		return "id", 0, nil
	}
	require.NoError(t, createNetwork(t.Context(), docker, "box-net", nil, "a=b"))
	require.Len(t, calls, 2, "a taken range: the next one")
	require.True(t, strings.HasPrefix(calls[1], "network create --internal --label a=b --subnet 10."), calls[1])
	require.True(t, strings.HasSuffix(calls[1], ".0/24 box-net"), calls[1])

	calls, answers = nil, []string{"network with name box-net already exists"}
	require.NoError(t, createNetwork(t.Context(), docker, "box-net", nil), "a retry goes on with its network")
	calls, answers = nil, []string{"permission denied"}
	require.ErrorContains(t, createNetwork(t.Context(), docker, "box-net", nil), "permission denied")
	require.Len(t, calls, 1)
}

func TestCheckEndpointReach(t *testing.T) {
	for name, c := range map[string]struct {
		out   []string
		code  int
		away  bool
		calls int
	}{
		"it answers":             {[]string{"reached\n"}, 0, false, 1},
		"no connection":          {[]string{"away\n", "away\n"}, 0, true, 2},
		"only a short break":     {[]string{"away\n", "reached\n"}, 0, false, 2},
		"nothing could be tried": {[]string{""}, 0, false, 1},
		"Docker refused":         {[]string{"docker: the daemon went away"}, 125, false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			n := 0
			err := tryEndpoint(t.Context(), func(_ context.Context, args ...string) (string, int, error) {
				require.Contains(t, strings.Join(args, " "), "--network bridge")
				require.Equal(t, []string{"model.example.com", "443", strconv.Itoa(reachConnect)}, args[len(args)-3:])
				n++
				return c.out[n-1], c.code, nil
			}, "model.example.com:443", "image", 0, zap.NewNop())
			require.Equal(t, c.calls, n)
			if c.away {
				require.ErrorIs(t, err, errEndpointAway)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// allButOne are addresses in every range but the last.
func allButOne() []string {
	hosts := make([]string, 0, 4095)
	for i := range 4095 {
		hosts = append(hosts, fmt.Sprintf("https://10.%d.%d.9", 224+i>>8, i&255))
	}
	return hosts
}

// Every network the runner makes keeps clear of the hosts that are needed.
func TestNetworks_KeepClearOfTheHosts(t *testing.T) {
	t.Parallel()
	const left = "--subnet 10.239.255.0/24"
	var made []string
	docker := func(_ context.Context, args ...string) (string, int, error) {
		if args[0] == "network" && args[1] == "create" {
			made = append(made, strings.Join(args, " "))
			return "enough", 1, nil
		}
		return "", 0, nil
	}
	hosts := allButOne()

	a := &AgentRun{Run: &proto.Run{ID: "6b15b5ac120000000000afab"}, HubURL: hosts[1], Endpoint: HostEndpoint{Base: hosts[0], Key: "invented-key"}, Workspace: t.TempDir(), ConfigDir: t.TempDir(), Extra: agentConfig{Hosts: hosts[2:]}}
	box, _, err := a.sandbox()
	require.NoError(t, err)
	d := box.(transport.DockerSandbox)
	require.Equal(t, hostPort(hosts[0]), endpointOf(&d))
	require.ErrorContains(t, createSandboxNetwork(t.Context(), docker, &d), "enough")

	v := &verifier{CacheDir: t.TempDir(), docker: docker, Avoid: hosts}
	_, err = v.bringUp(t.Context(), startPlan(t), "chk", nil)
	require.ErrorContains(t, err, "enough")

	checkout := gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "compose.yaml"), []byte("services:\n  app:\n    image: x\n"), 0o600))
	run(t, checkout, "add", "compose.yaml")
	run(t, checkout, "commit", "-q", "-m", "compose")
	run(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
	up, err := v.composeUp(t.Context(), &VerifyPlan{Folder: t.TempDir(), Checkout: checkout, Browser: &BrowserSpec{Compose: "compose.yaml", Service: "app"}}, "chk", nil)
	require.ErrorContains(t, err, "enough")
	up.cleanup()

	require.Len(t, made, 3)
	for _, m := range made {
		require.Contains(t, m, left)
	}

	l := &Loop{HubURL: "https://hub.example.com"}
	require.Equal(t, []string{"https://hub.example.com", "https://model.example.com"}, l.hostsToAvoid(&proto.Run{EndpointBase: "https://model.example.com", EndpointKey: "invented-key"}))
}

func TestCreateNetwork_AWideNetworkOfTheMachine(t *testing.T) {
	var made string
	docker := func(_ context.Context, args ...string) (string, int, error) {
		made = strings.Join(args, " ")
		return "", 0, nil
	}
	avoid := make([]netip.Prefix, 0, 4096)
	avoid = append(avoid, netip.MustParsePrefix("10.0.0.0/8"))
	require.NoError(t, createNetwork(t.Context(), docker, "box-net", avoid))
	for _, h := range allButOne() {
		avoid = append(avoid, netip.PrefixFrom(netip.MustParseAddr(hostName(h)), 32))
	}
	require.NoError(t, createNetwork(t.Context(), docker, "box-net", avoid))
	require.Contains(t, made, "10.239.255.0/24", "the VPN has all of 10.*, the hosts still stay free")
}
