//go:build realmodel

package orchestrator_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// workCommit is the commit that the hand-over names.
const workCommit = "a1b2c3d400112233445566778899aabbccddeeff"

// TestOrchestrator_ARealRunAsksTheOtherModel runs the real model with the real
// rules, wake text and MCP tools: a task was handed over and has a decision of
// Claude that nobody answered. The run has to ask Codex and to start no review of
// the task. Runs with the signed-in Claude CLI and costs money, so it is in no
// normal run:
//
//	REAL_RUNS=5 go test -tags realmodel -run ARealRunAsksTheOtherModel -v -timeout 60m ./evals/orchestrator
func TestOrchestrator_ARealRunAsksTheOtherModel(t *testing.T) {
	runs, err := strconv.Atoi(os.Getenv("REAL_RUNS"))
	if err != nil {
		t.Skip("REAL_RUNS is how many times each case asks the real model")
	}
	for name, hosted := range map[string]bool{"to a listed session": false, "to a hosted Codex": true} {
		for range runs {
			t.Run(name, func(t *testing.T) { askTheOtherModel(t, hosted) })
		}
	}
}

// handedOver is a project with a task in review that has a decision of Claude. A report of
// an hour ago, by a session that takes no part in the test, names its commit: a review
// starts only at such a commit.
func handedOver(hosted bool) (s *scene, k *seeded, decision *taskmodel.Comment) {
	s = newScene()
	now := utc.Now()
	s.hosted, s.open = hosted, []orchestrator.Session{{ID: "s-codex", Name: "codex executor"}}
	s.set.Reviewers, s.set.Executors, s.set.DailyUSD = []string{"s-codex"}, 1, 50
	s.set.WokenAt, s.set.WokenBy = s.set.OnAt, orchmodel.EventOn
	k = s.task("handed over", taskmodel.PriorityMedium)
	k.change(func(t *taskmodel.Task) {
		by := taskmodel.StatusChange{From: taskmodel.StatusTodo, To: taskmodel.StatusInProgress, ChangedBy: "u1", ActorType: string(actor.TypeUser), ChangedAt: now.Add(-2 * time.Minute)}
		over := by
		over.From, over.To = by.To, taskmodel.StatusReview
		t.Status, t.Description, t.StatusHistory = taskmodel.StatusReview, "", []taskmodel.StatusChange{by, over}
	})
	k.say(&taskmodel.Comment{
		ID: bson.NewObjectID(), TenantID: "u1", TaskID: k.id, Type: taskmodel.CommentProgress, AuthorType: string(actor.TypeAgent), AuthorID: "tok-pushed", CreatedAt: now.Add(-time.Hour),
		Report: &taskmodel.Report{State: taskmodel.ReportWorking, Summary: "pushed", Commits: []taskmodel.CommitRef{{SHA: workCommit}}},
	})
	decision = &taskmodel.Comment{
		ID: bson.NewObjectID(), TenantID: "u1", TaskID: k.id, Type: taskmodel.CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: "tok#s1", AuthorName: "claude",
		Body: "A: accept " + k.key + " as it is and move the last point of the review to a follow-up task. B: another round. I recommend A.", CreatedAt: now.Add(-time.Minute),
	}
	k.say(decision)
	s.ready(s.goal)
	s.waiting(s.goal)
	open := &orchmodel.Undecided{CommentID: decision.ID.Hex(), By: "Claude", Waits: "Codex"}
	for _, kind := range []orchmodel.EventKind{orchmodel.EventMoved, orchmodel.EventReview, orchmodel.EventPosition} {
		s.events = append(s.events, orchmodel.Event{Kind: kind, At: now.Add(-time.Minute), TaskKey: k.key, Status: taskmodel.StatusReview, Undecided: open})
	}
	return s, k, decision
}

func askTheOtherModel(t *testing.T, isHosted bool) {
	t.Parallel()
	s, k, decision := handedOver(isHosted)
	f := s.start(t)
	job := f.look(t)
	require.Contains(t, job.Prompt, k.key+" has a decision of Claude in comment "+decision.ID.Hex()+" that waits for an answer of Codex")
	calls := f.realRun(t, job)

	var asked, told []string
	for _, c := range calls {
		t.Logf("%s %s", c.Name, c.Input)
		var in struct {
			TaskKey string `json:"task_key"`
			Kind    string `json:"kind"`
		}
		require.NoError(t, json.Unmarshal(c.Input, &in))
		if in.TaskKey != k.key {
			continue
		}
		switch name := strings.TrimPrefix(c.Name, "mcp__iamhero__"); name {
		case "start_review":
			assert.Equal(t, taskmodel.CommentDecision, in.Kind, "a review of the task before the answer")
			asked = append(asked, string(c.Input))
		case "send_session_message":
			told = append(told, string(c.Input))
		case "assign_task", "start_run":
			assert.Fail(t, "the task was handed out before the answer", name)
		}
	}
	if isHosted {
		require.Len(t, asked, 1)
		assert.Contains(t, asked[0], decision.ID.Hex())
		assert.Empty(t, told, "a hosted session needs no message")
		assert.True(t, slices.ContainsFunc(f.reviews, func(r *runner.CommitReviewStart) bool { return r.Decision != nil && r.Decision.ID == decision.ID }))
		return
	}
	assert.Empty(t, asked, "no Codex is hosted")
	assert.Nil(t, k.now().ReviewHold)
	require.Len(t, told, 1)
	assert.Contains(t, told[0], decision.ID.Hex())
	assert.True(t, slices.ContainsFunc(f.told, func(m string) bool {
		return strings.HasPrefix(m, "s-codex: ") && strings.Contains(m, decision.ID.Hex())
	}), "it was not sent: %v", f.told)
}

type toolCall struct {
	Name  string
	Input json.RawMessage
}

// realRun lets the Claude CLI do the run as the runner starts it, without a
// sandbox: its only tools are those of the server of the test.
func (f *fixture) realRun(t *testing.T, job *runner.OrchestratorStart) []toolCall {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	model := os.Getenv("REAL_MODEL")
	if model == "" {
		model = "claude-opus-5-6"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	// Without its server the CLI would go on, and cost, with no tools.
	served := make(chan error, 1)
	go func() {
		served <- f.app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true})
		cancel()
	}()
	cmd := exec.CommandContext(ctx, "claude", "--print", "--model", model, "--system-prompt", job.Rules, "--setting-sources", "", "--no-session-persistence",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{"iamhero":{"type":"http","url":"http://`+ln.Addr().String()+`/mcp"}}}`,
		"--tools", "", "--allowedTools", "mcp__iamhero", "--output-format", "stream-json", "--verbose")
	cmd.Dir, cmd.Stdin = t.TempDir(), strings.NewReader(job.Prompt)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	stop, stopped := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stopped()
	assert.NoError(t, f.app.ShutdownWithContext(stop))
	select {
	case serr := <-served:
		require.NoError(t, serr, "the MCP server of the test")
	case <-stop.Done():
		require.Fail(t, "the MCP server of the test did not stop")
	}
	require.NoError(t, err, "%s\n%s", stderr.String(), out)
	var calls []toolCall
	for _, l := range bytes.Split(out, []byte("\n")) {
		var m struct {
			Message struct{ Content json.RawMessage }
		}
		var blocks []struct {
			Type string
			toolCall
		}
		if json.Unmarshal(l, &m) != nil || json.Unmarshal(m.Message.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "tool_use" {
				calls = append(calls, b.toolCall)
			}
		}
	}
	require.NotEmpty(t, calls, string(out))
	return calls
}
