package runnercli

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

// fakeHerdr answers like herdr-app and hc: claude works, then waits for the
// owner, then quits and the login shell comes back.
type fakeHerdr struct {
	mu     sync.Mutex
	calls  []string
	gets   int
	closed bool
	// seen: the hub knows that claude waits; until then it goes on waiting. nil = not asked.
	seen func() bool
}

func (f *fakeHerdr) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(args, " "))
	switch {
	case args[0] == "herdr-app" && args[2] == "space.new":
		return []byte(`{"space":"sp1","tab":"tb1","terminal":"t7"}`), nil
	case args[0] == "herdr-app" && args[2] == "space.close":
		f.closed = true
		return []byte(`{"ok":true}`), nil
	case args[0] == "hc" && args[1] == "get":
		f.gets++
		switch {
		case f.gets <= 2:
			return []byte(`{"state":"live","status":{"app":"claude-code","state":"working"},"foreground":{"argv":["claude"]}}`), nil
		case f.gets <= 6 || f.seen != nil && !f.seen():
			return []byte(`{"state":"live","status":{"app":"claude-code","state":"blocked"},"foreground":{"argv":["claude"]}}`), nil
		}
		return []byte(`{"state":"live","foreground":{"argv":["/bin/zsh","-li"]}}`), nil
	}
	return []byte(`{"error":"unexpected"}`), nil
}

func (f *fakeHerdr) joined() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, "\n")
}

func TestHandsOn_ResumeUsesTheSessionAndNoPrompt(t *testing.T) {
	fh := &fakeHerdr{}
	h := &HandsOn{Herdr: &Herdr{Run: fh.run}, Run: &proto.Run{TaskKey: "HERO-9", ResumeSession: "0a1b2c3d-1111-4222-8333-444455556666"}, Folder: "/x", Poll: time.Millisecond, Untrusted: true}
	done, _, err := h.Start(context.Background())
	require.NoError(t, err)
	<-done
	calls := fh.joined()
	require.Contains(t, calls, `--argv ["claude","--resume","0a1b2c3d-1111-4222-8333-444455556666","--disallowedTools","Bash(git clone:*)","--permission-mode","default","--setting-sources","user"] --focus false`+"\n", "no task after the args")
	require.NotContains(t, calls, "--session-id")
	require.NotContains(t, calls, "--task", "a resumed session gets no prompt")
}

func TestHandsOn_HerdrNotOpen(t *testing.T) {
	h := &HandsOn{Herdr: &Herdr{Run: func(context.Context, ...string) ([]byte, error) {
		return []byte(`{"error":"no window"}`), nil
	}}, Run: &proto.Run{TaskKey: "HERO-9"}, Folder: "/x"}
	_, _, err := h.Start(context.Background())
	require.ErrorContains(t, err, "is herdr open on this machine?")
}

// scriptedHerdr answers hc get with terminal, and space.close with closeErr
// (HERO-159 review cases).
type scriptedHerdr struct {
	terminal string
	closeErr bool
}

func (s *scriptedHerdr) run(_ context.Context, args ...string) ([]byte, error) {
	switch {
	case args[0] == "herdr-app" && args[2] == "space.new":
		return []byte(`{"space":"sp1","terminal":"t7"}`), nil
	case args[0] == "herdr-app" && args[2] == "space.close":
		if s.closeErr {
			return []byte(`{"error":"cannot close"}`), nil
		}
		return []byte(`{"ok":true}`), nil
	case args[0] == "hc" && args[1] == "get":
		return []byte(s.terminal), nil
	}
	return []byte(`{"ok":true}`), nil
}

func TestHandsOn_TerminalGoneOrFinishedEndsTheRun(t *testing.T) {
	for name, term := range map[string]string{
		"finished": `{"state":"finished"}`,
		"removed":  `{"error":{"kind":"not_found","message":"no terminal"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			sh := &scriptedHerdr{terminal: term}
			h := &HandsOn{Herdr: &Herdr{Run: sh.run}, Run: &proto.Run{ID: runA, TaskKey: "HERO-9"}, Folder: "/x", SessionID: "1894d489-02c0-426e-a7c3-743a9590b1e3", Poll: time.Millisecond}
			done, _, err := h.Start(context.Background())
			require.NoError(t, err)
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(15 * time.Second):
				t.Fatal("a gone terminal did not end the run")
			}
		})
	}
}

// A shell before claude ever ran is claude still starting, not its end.
func TestHandsOn_ShellBeforeClaudeIsNotTheEnd(t *testing.T) {
	sh := &scriptedHerdr{terminal: `{"state":"live","foreground":{"argv":["/bin/zsh"]}}`}
	h := &HandsOn{Herdr: &Herdr{Run: sh.run}, Run: &proto.Run{ID: runA, TaskKey: "HERO-9"}, Folder: "/x", SessionID: "1894d489-02c0-426e-a7c3-743a9590b1e3", Poll: time.Millisecond}
	done, stop, err := h.Start(context.Background())
	require.NoError(t, err)
	defer stop()
	select {
	case <-done:
		t.Fatal("ended before claude ran")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestHandsOn_StopEndsEvenWhenHerdrCannotClose(t *testing.T) {
	sh := &scriptedHerdr{terminal: `{"state":"live","status":{"app":"claude-code","state":"working"}}`, closeErr: true}
	h := &HandsOn{Herdr: &Herdr{Run: sh.run}, Run: &proto.Run{ID: runA, TaskKey: "HERO-9"}, Folder: "/x", SessionID: "1894d489-02c0-426e-a7c3-743a9590b1e3", Poll: time.Millisecond}
	done, stop, err := h.Start(context.Background())
	require.NoError(t, err)
	stop()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("stop hung on a space herdr would not close")
	}
}

func TestHandsOn_ResumeNeedsAUUID(t *testing.T) {
	h := &HandsOn{Herdr: &Herdr{Run: (&scriptedHerdr{}).run}, Run: &proto.Run{ID: runA, TaskKey: "HERO-9", ResumeSession: "--dangerously-skip-permissions"}, Folder: "/x", Poll: time.Millisecond}
	_, _, err := h.Start(context.Background())
	require.ErrorContains(t, err, "not a uuid")
}

func TestHerdr_RunsOnlyHerdrPrograms(t *testing.T) {
	h := &Herdr{Run: func(context.Context, ...string) ([]byte, error) { return []byte(`{}`), nil }}
	require.ErrorContains(t, h.call(context.Background(), nil, "sh", "-c", "x"), "not a herdr program")
}

// A repo run's worktree is on hero/<TASK>, a branch an agent committed to:
// its project settings (hooks, MCP) are not loaded (HERO-263). A scratch
// run has none.
func TestHandsOnUntrusted(t *testing.T) {
	require.True(t, handsOnUntrusted(&proto.Run{Repos: []string{"a/b"}}))
	require.True(t, handsOnUntrusted(&proto.Run{TakeOver: true}))
	require.False(t, handsOnUntrusted(&proto.Run{}))
}
