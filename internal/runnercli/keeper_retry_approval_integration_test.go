//go:build night

package runnercli

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
)

// permissionAgent asks for a command after its first answer, and works on once
// it is told.
var permissionAgent = strings.NewReplacer(
	`"text":"working"}]}}' ;;`, `"text":"working"}]}}'
          [ -e "$AGENT_LOG.asked" ] || { touch "$AGENT_LOG.asked"; say '{"type":"control_request","request_id":"req-1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make release"},"tool_use_id":"tu-1"}}'; } ;;`,
	`    *'"type":"user"'*)`, `    *control_response*req-1*)
      echo "ANSWER $line" >> "$AGENT_LOG" ;;
    *'"type":"user"'*)`,
).Replace(listeningAgent)

// Only the connection to the agent was lost: it lives and still waits for its
// answer. Nobody says that it stopped, and after Retry the request is there
// again, and the answer reaches it.
func TestRetry_LiveAgentKeepsItsRequest(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(*sendEnv) func(){
		"the new runner does not reach it": (*sendEnv).disconnect,
		"the connection breaks":            (*sendEnv).cut,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := startSendEnv(t, permissionAgent, true, func(e *sendEnv) {
				e.approvals = &service.SessionApprovals{Runs: e.runs, Store: e.cmds.Store.(service.ApprovalStore), Tasks: anyTask{}}
				e.tune = func(sc *client.SessionConfig) { setPermissions(sc, &proto.Run{}) }
			})
			open := func() bool { return len(e.fresh().PendingApprovals()) == 1 }
			require.True(t, e.waitForHub(open, 20*time.Second))
			asked := e.fresh().PendingApprovals()[0]

			reconnect := lose(e)
			require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue != "" }, 30*time.Second))
			require.Equal(t, model.KeeperLost, e.fresh().KeeperIssue)
			require.True(t, e.fresh().OutOfReach())
			reconnect()
			press := e.web("")
			require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
			e.executed(press.ID)
			require.Empty(t, e.fresh().KeeperIssue)
			require.True(t, e.waitForHub(open, 20*time.Second), "the agent still waits, so the request has to show")
			again := e.fresh().PendingApprovals()[0]
			require.Equal(t, asked.Handle, again.Handle)
			require.NotContains(t, e.log(), "ANSWER ", "the agent got no answer while nobody held it")
			require.NoError(t, e.approvals.AnswerOnWeb(e.person(), service.WebAnswer{Run: e.run.ID.Hex(), Handle: again.Handle, Decision: model.Allow, Epoch: e.run.LeaseEpoch}))
			eventually(t, func() bool { return strings.Contains(e.log(), "ANSWER ") }, 20*time.Second, 50*time.Millisecond)
			require.Equal(t, 1, strings.Count(e.log(), "ANSWER "))
			require.Regexp(t, `ANSWER .*"behavior":\s*"allow"`, e.log(), "the person's answer, no error")
			require.Equal(t, 1, strings.Count(e.log(), "START "), "the same agent")
		})
	}
}

// cut puts a relay between a new runner and the keeper, and breaks it once the
// runner follows the agent and has seen its request.
func (e *sendEnv) cut() func() {
	e.t.Helper()
	e.stop()
	dir, _ := e.keeperDir()
	sock := filepath.Join(dir, "sock")
	require.NoError(e.t, os.Rename(sock, sock+".real"))
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	require.NoError(e.t, err)
	ln.SetUnlinkOnClose(false)
	e.t.Cleanup(func() { _ = ln.Close() })
	var mu sync.Mutex
	var broken bool
	var open []net.Conn
	before := int64(-1) // the count when the new runner came
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			k, err := net.Dial("unix", sock+".real")
			mu.Lock()
			if err != nil || broken {
				_ = c.Close()
				if err == nil {
					_ = k.Close()
				}
				mu.Unlock()
				continue
			}
			if before < 0 {
				before = e.syncs.Load()
			}
			open = append(open, c, k)
			mu.Unlock()
			go func() { _, _ = io.Copy(c, k); _ = c.Close() }()
			go func() { _, _ = io.Copy(k, c); _ = k.Close() }()
		}
	}()
	e.pool = e.open()
	require.True(e.t, e.waitForHub(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return before >= 0 && e.syncs.Load() > before
	}, 20*time.Second), "the new runner has the request")
	mu.Lock()
	broken = true
	for _, c := range open {
		_ = c.Close()
	}
	mu.Unlock()
	return func() { require.NoError(e.t, os.Rename(sock+".real", sock)) }
}

// disconnect restarts the runner while the keeper cannot be reached; the
// returned function makes the keeper reachable again.
func (e *sendEnv) disconnect() func() {
	e.t.Helper()
	e.stop()
	dir, _ := e.keeperDir()
	sock := filepath.Join(dir, "sock")
	require.NoError(e.t, os.Rename(sock, sock+".real"))
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	require.NoError(e.t, err)
	ln.SetUnlinkOnClose(false)
	e.t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	e.pool = e.open()
	return func() { require.NoError(e.t, os.Rename(sock+".real", sock)) }
}
