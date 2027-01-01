package dockermongo

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"iamhero.dev/pkg/dockertool"
)

// Replaceable makes a server of its own the shared one of this test. After swap another
// MongoDB, other, has its port, as when the shared server ended and somebody else got it:
// the open connections are cut, a client that a test kept goes on with other.
func Replaceable(t testing.TB) (swap func(), other *Container) {
	t.Helper()
	dockertool.SkipIfUnavailable(t)
	StopShared()
	t.Setenv(dockertool.PoolEnv, "")
	servers := make([]*Container, 2)
	for i := range servers {
		c, err := Start()
		if err != nil {
			t.Fatalf("start mongo container: %v", err)
		}
		t.Cleanup(func() { giveBackEmpty(t, c) })
		servers[i] = c
	}
	for c := takeIdle(); c != nil; c = takeIdle() { // of the tests before, it would be taken first
		if err := c.remove(); err != nil {
			t.Fatalf("remove an idle container: %v", err)
		}
	}
	swapped := make(chan struct{})
	address, cut := forward(t, func() string {
		select {
		case <-swapped:
			return hostPort(servers[1])
		default:
			return hostPort(servers[0])
		}
	})
	usePool(t, address, servers[0])
	t.Cleanup(StopShared)
	return func() { close(swapped); cut() }, servers[1]
}

// usePool makes a pool of one server, that of c, reached at the address.
func usePool(t testing.TB, address string, c *Container) {
	t.Helper()
	dir := t.TempDir()
	line := "mongodb://" + address + "/?timeoutMS=15000 " + c.Resource.Container.Config.Hostname
	if err := os.WriteFile(filepath.Join(dir, "1.mongo"), []byte(line), 0o600); err != nil {
		t.Fatalf("write the address: %v", err)
	}
	t.Setenv(dockertool.PoolEnv, dir)
}

// forward returns an address whose connections go to the one that to returns, each time
// asked again; "" is nobody. cut closes those that are open.
func forward(t testing.TB, to func() string) (address string, cut func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // closed at the end of the test
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var mu sync.Mutex
	var open []net.Conn
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			// Before to is asked: a connection that cut misses goes to the new address.
			mu.Lock()
			open = append(open, in)
			mu.Unlock()
			go func() {
				defer func() { _ = in.Close() }()
				out, err := net.Dial("tcp", to()) //nolint:noctx // ends with its connection
				if err != nil {
					return
				}
				defer func() { _ = out.Close() }()
				go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
				_, _ = io.Copy(in, out)
			}()
		}
	}()
	return l.Addr().String(), func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range open {
			_ = c.Close()
		}
		open = nil
	}
}

func hostPort(c *Container) string {
	host, _, _ := strings.Cut(strings.TrimPrefix(c.URI, "mongodb://"), "/")
	return host
}
