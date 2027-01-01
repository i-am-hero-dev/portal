package sessionrelay

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/sessionrelay/piext"
)

// realPi runs the extension itself under node, in its own home folder. settle
// ends the run with an answer.
func realPi(t *testing.T) (dir string, settle func(answer string)) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	if exec.Command(node, "-e", "process.exit(process.features.typescript ? 0 : 1)").Run() != nil {
		t.Skip("this node does not read TypeScript (22.18 or newer does)")
	}
	home := shortDir(t)
	ext := filepath.Join(home, "iamhero.ts")
	require.NoError(t, os.WriteFile(ext, piext.Rendered(), 0o600))
	conf := filepath.Join(home, ".config", "iamhero")
	require.NoError(t, os.MkdirAll(conf, 0o700))
	require.NoError(t, AddPiAllow(filepath.Join(conf, PiAllowName), "/w"))
	host, err := filepath.Abs(filepath.Join("testdata", "pi_host.mjs"))
	require.NoError(t, err)
	cmd := exec.Command(node, host, ext) //nolint:gosec // the test's own files
	cmd.Env = append(os.Environ(), "HOME="+home)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	dir = PiDir(home)
	require.Eventually(t, func() bool { return len(DiscoverPi(dir, func(int) bool { return true })) == 1 }, 10*time.Second, 20*time.Millisecond)
	lines := bufio.NewReader(out)
	return dir, func(answer string) {
		t.Helper()
		_, err := io.WriteString(in, "answer "+answer+"\n")
		require.NoError(t, err)
		_, err = lines.ReadString('\n')
		require.NoError(t, err)
	}
}

// cutPi puts a socket in front of Pi's, so that the test can end the relay's
// connections as a restart does, and returns the function that does it.
func cutPi(t *testing.T, dir string) (cut func()) {
	t.Helper()
	s := DiscoverPi(dir, func(int) bool { return true })[0]
	inner := s.Sock + ".pi"
	require.NoError(t, os.Rename(s.Sock, inner))
	ln, err := net.Listen("unix", s.Sock)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	conns := make(chan net.Conn, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			p, err := net.Dial("unix", inner)
			if err != nil {
				_ = c.Close()
				continue
			}
			conns <- p
			go func() { _, _ = io.Copy(p, c); _ = p.Close() }()
			go func() { _, _ = io.Copy(c, p); _ = c.Close() }()
		}
	}()
	return func() { _ = (<-conns).Close() }
}

// restartPi writes the state a relay leaves that was stopped after it
// delivered m1, and starts the next relay on it. The first relay is left
// without its connection, so it cannot answer.
func restartPi(t *testing.T, dir string) (hub *fakeHub, next func() *Relay) {
	t.Helper()
	hub = newFakeHub(t, []Leased{{ID: "m1", SessionID: "pi-s1", Text: "review it"}})
	state := filepath.Join(t.TempDir(), "relay-state.json")
	relay := func() *Relay {
		r := piRelay(t, hub, dir)
		r.StatePath = state
		return r
	}
	cut := cutPi(t, dir)
	first := relay()
	require.NoError(t, first.Once(context.Background()))
	require.Equal(t, []Result{{"m1", Delivered}}, hub.settled)
	left, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.NotContains(t, string(left), "review it", "the text stays out of the file")
	cut()
	require.Eventually(t, func() bool { return !waits(first) }, 8*time.Second, 5*time.Millisecond)
	// A process that is gone does not write its file any more; this one did.
	require.NoError(t, os.WriteFile(state, left, 0o600)) //nolint:gosec // the test's own file
	return hub, relay
}

func TestPi_RunEndsAfterTheRestart(t *testing.T) {
	dir, settle := realPi(t)
	hub, next := restartPi(t, dir)
	r := next()
	require.NoError(t, r.Once(context.Background()))
	time.Sleep(100 * time.Millisecond)
	require.Equal(t, 1, awaited(r), "still waiting")
	settle("looks good")
	oneReply(t, r, hub, "pi-s1: looks good")
}

func TestPi_RunEndedWhileNoRelayRan(t *testing.T) {
	dir, settle := realPi(t)
	hub, next := restartPi(t, dir)
	settle("looks good")
	r := next()
	require.NoError(t, r.Once(context.Background()))
	oneReply(t, r, hub, "pi-s1: looks good")
}

// A Pi that has no answer, or runs an extension that cannot give one later,
// ends the wait; one that is not reachable is asked again.
func TestPiAwait_NoAnswer(t *testing.T) {
	for reply, final := range map[string]bool{
		`{"ok":false,"error":"no answer"}`: true,
		`{"ok":true,"dup":true}`:           true,
		`not json`:                         false,
	} {
		sock := filepath.Join(shortDir(t), "p.sock")
		ln, err := net.Listen("unix", sock)
		require.NoError(t, err)
		go func() {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			_, _ = bufio.NewReader(c).ReadString('\n')
			_, _ = fmt.Fprintln(c, reply)
			_ = c.Close()
		}()
		_, _, err = piAwait(sock, "m1", "s1")
		require.Error(t, err)
		assert.Equal(t, final, errors.Is(err, errPiNoAnswer), reply)
		_ = ln.Close()
	}
}
