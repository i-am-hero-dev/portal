package runnercli

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/i-am-hero-dev/agents/transport"

	"iamhero.dev/internal/runner/proto"
)

// Docker gives a network without a range the next free one of its own list,
// home networks (192.168.*) among them. A range that has the model endpoint's
// address cuts every container off from it. So the networks of the runner get
// a range from a part of 10.* that Docker never gives out by itself.

// sandboxRanges is where the networks come from: 4096 of them.
var sandboxRanges = netip.MustParsePrefix("10.224.0.0/12")

// rangeTries is how many ranges are tried when Docker says one is taken.
const rangeTries = 20

// imageLabel on a sandbox network says which image its agent runs, so the
// sweep of the tests knows the networks that tests left.
const imageLabel = "iamhero.image"

// dockerFunc runs docker: its output, exit code, and an error when it could
// not run at all.
type dockerFunc func(ctx context.Context, args ...string) (string, int, error)

// createNetwork makes an internal Docker network whose range has none of the
// addresses, and which meets none of the networks unless they leave nothing
// free. One of that name that is already there stays as it is.
func createNetwork(ctx context.Context, docker dockerFunc, name string, avoid []netip.Prefix, labels ...string) error {
	args := make([]string, 0, 3+2*len(labels))
	args = append(args, "network", "create", "--internal")
	for _, l := range labels {
		args = append(args, "--label", l)
	}
	var out string
	for range rangeTries {
		subnet, err := freeRange(avoid)
		if err != nil { // a wide network of a VPN: at least not the hosts
			subnet, err = freeRange(slices.DeleteFunc(slices.Clone(avoid), func(p netip.Prefix) bool { return !p.IsSingleIP() }))
		}
		if err != nil {
			return err
		}
		var code int
		out, code, err = docker(ctx, append(args[:len(args):len(args)], "--subnet", subnet.String(), name)...)
		switch {
		case err != nil:
			return fmt.Errorf("docker network: %w", err)
		case code == 0, strings.Contains(out, "already exists"):
			return nil
		case !strings.Contains(strings.ToLower(out), "overlap"):
			return fmt.Errorf("docker network: %s", tail(out, 300))
		}
	}
	return fmt.Errorf("docker network: no free range: %s", tail(out, 300))
}

// freeRange picks a /24 of sandboxRanges that meets none of the prefixes.
func freeRange(avoid []netip.Prefix) (netip.Prefix, error) {
	base := sandboxRanges.Addr().As4()
	first := rand.IntN(4096) //nolint:gosec // only spreads the ranges
	for i := range 4096 {
		n := (first + i) % 4096
		p := netip.PrefixFrom(netip.AddrFrom4([4]byte{base[0], base[1] + byte(n>>8), byte(n), 0}), 24)
		free := true
		for _, a := range avoid {
			free = free && !p.Overlaps(a)
		}
		if free {
			return p, nil
		}
	}
	return netip.Prefix{}, errors.New("docker network: every range meets an address of this machine or of the endpoint")
}

// addressesToAvoid are the networks this machine is in and the addresses of the
// hosts (URLs or host:port). A host that has no address now is left out: the
// check before the start tells when it cannot be reached.
func addressesToAvoid(ctx context.Context, hosts ...string) []netip.Prefix {
	var out []netip.Prefix
	addrs, _ := net.InterfaceAddrs() //nolint:errcheck // then only the hosts are known
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if p, err := netip.ParsePrefix(n.String()); err == nil {
				out = append(out, p.Masked())
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	seen := map[string]bool{}
	for _, h := range hosts {
		h = hostName(h)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip4", h) //nolint:errcheck // see above
		for _, ip := range ips {
			ip = ip.Unmap()
			out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
		}
	}
	return out
}

// hostsToAvoid are the hosts a run needs while its checks run.
func (l *Loop) hostsToAvoid(r *proto.Run) []string {
	hosts := []string{l.HubURL}
	if ep, err := l.endpoint(r); err == nil {
		hosts = append(hosts, ep.Base)
	}
	return hosts
}

func hostName(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Hostname()
	}
	if h, _, err := net.SplitHostPort(raw); err == nil {
		return h
	}
	return raw
}

// createSandboxNetwork makes the network of a Docker box before the library
// does, which takes one of that name as it is.
func createSandboxNetwork(ctx context.Context, docker dockerFunc, d *transport.DockerSandbox) error {
	hosts := append([]string{}, d.Sandbox.Network.Allow...)
	for i := range d.Routes {
		hosts = append(hosts, d.Routes[i].Upstream)
	}
	name := d.Sandbox.Name
	return createNetwork(ctx, docker, name+"-net", addressesToAvoid(ctx, hosts...), sandboxLabel+"="+name, imageLabel+"="+d.Sandbox.Image)
}
