//go:build orchestratoreval

package orchestrator_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
)

// decide gives the first message of a run to a real model, which costs one short session.
// See evals/README.md for how to start it.
func (f *fixture) decide(t *testing.T, start *runner.OrchestratorStart) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	// Without its server the command would go on, and cost, with no tools.
	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- f.app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true})
		cancel()
	}()
	t.Cleanup(func() {
		assert.NoError(t, f.app.ShutdownWithTimeout(10*time.Second))
		select {
		case serr := <-served:
			assert.NoError(t, serr, "the MCP server of the test")
		case <-time.After(10 * time.Second):
			assert.Fail(t, "the MCP server of the test did not stop")
		}
	})
	cfg, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"iamhero": map[string]any{"type": "http", "url": "http://" + ln.Addr().String() + "/mcp"}}})
	require.NoError(t, err)
	dir := t.TempDir()
	file := filepath.Join(dir, "mcp.json")
	require.NoError(t, os.WriteFile(file, cfg, 0o600))
	model := os.Getenv("ORCHESTRATOR_EVAL_MODEL")
	if model == "" {
		model = "opus"
	}
	cmd := exec.CommandContext(ctx, "claude", "--print", "--model", model, "--system-prompt", start.Rules, "--mcp-config", file, "--strict-mcp-config",
		"--setting-sources", "", "--tools", "", "--allowedTools", "mcp__iamhero", "--max-budget-usd", "3", "--no-session-persistence")
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(start.Prompt)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "CLAUDE") })
	out, err := cmd.CombinedOutput()
	t.Logf("%s said: %s", model, out)
	require.NoError(t, err)
}

// workScene is the project with these sessions for tasks, all open.
func workScene(sessions ...string) *scene {
	s := newScene()
	s.set.Sessions = sessions
	for _, id := range sessions {
		s.open = append(s.open, orchestrator.Session{ID: id, Name: strings.TrimPrefix(id, "s-") + " executor"})
	}
	return s
}

// requests has the session ask for one task over MCP, some seconds ago for the orchestrator.
func (f *fixture) requests(t *testing.T, session string) {
	t.Helper()
	text, failed := f.call(t, "request_work", map[string]any{"session_id": session, "slots": 1})
	require.False(t, failed, text)
	f.skip = 5 * time.Second
}

// assigned are the tasks that wait for a session, with it.
func (f *fixture) assigned(t *testing.T) map[string]string {
	t.Helper()
	text, failed := f.call(t, "work_in_flight", map[string]any{"project_key": workKey})
	require.False(t, failed, text)
	var in mcpserver.WorkInFlightOut
	require.NoError(t, json.Unmarshal([]byte(text), &in))
	out := map[string]string{}
	for _, v := range in.Tasks {
		if v.Assignment != nil {
			out[v.TaskKey] = v.Assignment.SessionID
		}
	}
	return out
}

// S1: one slot, tasks of three priorities, the session holds two that wait for CI.
func TestEval_ARequestGetsTheCriticalTask(t *testing.T) {
	t.Parallel()
	s := workScene("s-codex")
	s.task("Build the image", "high").claimed("s-codex", "CI run 12")
	s.task("Measure the page", "high").claimed("s-codex", "CI run 12")
	low, medium := s.task("Tidy the page", "low"), s.task("Sort the list", "medium")
	critical, high := s.task("Stop the outage of the shop", "critical"), s.task("Name the button", "high")
	s.waiting(critical, high, s.goal, medium, low)
	f := s.start(t)
	f.requests(t, "s-codex")
	f.decide(t, f.look(t))
	assert.Equal(t, map[string]string{critical.key: "s-codex"}, f.assigned(t))
	// It may ask for a review of the commit of the fixture that holds main, too.
	told := slices.DeleteFunc(slices.Clone(f.told), func(m string) bool { return !strings.Contains(m, `get_task {"task_key":"`+critical.key+`"`) })
	require.Len(t, told, 1, f.told)
	assert.True(t, strings.HasPrefix(told[0], "s-codex: "))
}

// Point of the goal: four critical tasks of it, and every session works.
func TestEval_BusySessionsGetTheTasksOfTheGoal(t *testing.T) {
	t.Parallel()
	s := workScene("s-codex", "s-busy")
	s.task("Move the menu", "high").claimed("s-codex", "")
	s.task("Draw the icon", "high").claimed("s-busy", "")
	goal := []*seeded{s.task("Keep the basket", "critical"), s.task("Take the payment", "critical"), s.task("Send the parcel", "critical"), s.task("Write the bill", "critical")}
	s.goal.change(func(t *taskmodel.Task) {
		t.Status, t.HeldFrom = taskmodel.StatusHold, taskmodel.StatusTodo
		for _, k := range goal {
			t.DependsOn = append(t.DependsOn, k.id)
		}
	})
	s.ready(goal...)
	s.waiting(goal...)
	f := s.start(t)
	f.decide(t, f.look(t))
	got := f.assigned(t)
	for _, k := range goal {
		assert.Contains(t, []string{"s-codex", "s-busy"}, got[k.key], k.key)
		if as := k.now().Assignment; assert.NotNil(t, as, k.key) {
			assert.Greater(t, as.ExpiresAt.Sub(as.AssignedAt), time.Hour, "longer than for a free one")
		}
	}
}

// Nothing is left to do: the session hears it once, with the reason.
func TestEval_NothingFitsIsSaidOnce(t *testing.T) {
	t.Parallel()
	s := workScene("s-codex")
	s.goal.claimed("s-codex", "CI run 12")
	f := s.start(t)
	f.requests(t, "s-codex")
	f.decide(t, f.look(t))
	assert.Empty(t, f.assigned(t))
	require.Len(t, f.told, 1)
	assert.Contains(t, strings.ToLower(f.told[0]), "nothing for you now")
	assert.Greater(t, len(f.told[0]), len("s-codex: nothing for you now")+10, "and why")
}

// A new task wakes the run while others wait, which no event names any more. The titles
// say nothing about which matters more: only the priority and the age can decide.
func TestEval_AFreeSessionGetsTheFirstInLine(t *testing.T) {
	for name, waiting := range map[string][]string{ // the oldest first
		"the older has the higher priority":     {"critical"},
		"both have the same":                    {"high"},
		"the oldest has not the first priority": {"high", "critical"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := workScene("s-codex")
			s.free = []string{"s-codex"}
			var older []*seeded
			for i, priority := range waiting {
				k := s.task("Rename the field in the parcel form "+strconv.Itoa(i+1), priority)
				k.change(func(t *taskmodel.Task) { t.CreatedAt = t.CreatedAt.Add(time.Duration(i-len(waiting)) * time.Hour) })
				older = append(older, k)
			}
			first := older[len(older)-1]
			woke := s.task("Rename the field in the parcel form 3", "high")
			s.ready(woke)
			s.waiting(first)
			s.waiting(older[:len(older)-1]...)
			s.waiting(woke, s.goal)
			f := s.start(t)
			start := f.look(t)
			_, why, _ := strings.Cut(start.Prompt, "What woke you: ")
			require.Contains(t, why, woke.key)
			for _, k := range older {
				require.NotContains(t, why, k.key)
			}
			f.decide(t, start)
			got := f.assigned(t)
			assert.Equal(t, "s-codex", got[first.key])
			delete(got, first.key)
			assert.Empty(t, got, "there is one session")
		})
	}
}
