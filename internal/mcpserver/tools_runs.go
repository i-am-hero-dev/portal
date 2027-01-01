// Package mcpserver — tools_runs.go: start_run, the owner's way to hand a
// task to an agent on one of their machines from an MCP client.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// RunStarter queues a run; implemented by the Runs adapter when the runner
// part is wired (asserted, so Runs fakes in tests need not implement it).
type RunStarter interface {
	StartRun(ctx context.Context, taskID, mode, machine, pipeline string) (*RunView, error)
}

// ExecutorStarter starts a run for the orchestrator of the task's project,
// within its limits; asserted like RunStarter.
type ExecutorStarter interface {
	StartExecutor(ctx context.Context, t *taskmodel.Task, may func(context.Context) error) (*RunView, error)
}

// StartRunIn is the start_run input.
type StartRunIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12; the task needs the agent tag"`
	Mode    string `json:"mode,omitempty" jsonschema:"auto (default), hands-on or test"`
	Machine string `json:"machine,omitempty" jsonschema:"runner name, e.g. studio; empty = any machine"`
	// Pipeline is free text here; the run service checks the name.
	Pipeline string `json:"pipeline,omitempty" jsonschema:"how an auto run works, e.g. codex-session@v1 or review@v1, for this run only; empty = the task's pipeline tag, else the project's default"`
}

// StartRunOut is the queued run.
type StartRunOut struct {
	TaskKey string   `json:"task_key"`
	Run     *RunView `json:"run,omitempty"`
	// Skipped says why the text was not reviewed before the work.
	Skipped string `json:"text_not_reviewed,omitempty"`
}

func (s *Server) addRunTools() {
	if _, ok := s.cfg.Runs.(RunStarter); !ok {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name:        "start_run",
		Description: "Owner tokens, and an orchestrator run for a task of its project (task_key alone, up to the project's limit of live runs): start an agent run of a task on one of your paired machines, as the Run button on the task page does. An orchestrator run is refused a task below critical while a step of a critical task has nobody. Example: {\"task_key\":\"HERO-12\",\"machine\":\"studio\"}. pipeline picks how it works: \"codex-session@v1\" is a Codex session hosted on that machine. Watch it with get_task (\"run\").",
	}, s.startRun)
	if _, ok := s.cfg.Runs.(SessionRetrier); ok {
		addTool(s.mcp, &mcp.Tool{
			Name:        "retry_session",
			Description: "Owner tokens only: continue the task's newest runner session after it lost its agent, as the Retry button on the session page does (the run says \"needs you: Retry\"). The runner connects to the agent again; if it has stopped, the runner starts it again and sends one message asking it to check what already happened. Refused while a retry is on its way, and for a session that cannot be continued. Example: {\"task_key\":\"HERO-12\"}.",
		}, s.retrySession)
	}
}

// requireOwnerToken lets through only the owner's own access: a browser
// session or a personal token without an area limit. A run token (an agent
// inside a run) and an area-limited token are refused, so an agent cannot
// start other agents on the owner's machines.
func requireOwnerToken(ctx context.Context) error {
	return requireOwnerTokenFor(ctx, "start runs")
}

// requireOwnerTokenFor refuses run tokens and area-limited tokens for an
// owner-only action, naming it in the refusal.
func requireOwnerTokenFor(ctx context.Context, what string) error {
	if tok := tokenhandlers.TokenFromContext(ctx); tok != nil && tok.IsRun() {
		return errx.Forbidden("a run token cannot " + what)
	}
	if isAssistantToken(ctx) {
		return errx.Forbidden("the task assistant cannot " + what)
	}
	if areascope.From(ctx) != nil {
		return errx.Forbidden("only a token without an area limit can " + what)
	}
	return nil
}

func (s *Server) startRun(ctx context.Context, _ *mcp.CallToolRequest, in StartRunIn) (*mcp.CallToolResult, StartRunOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, tokenmodel.ScopeTasksDispatch); err != nil {
		return nil, StartRunOut{}, err
	}
	if isOrchestrator(ctx) {
		return s.startExecutor(ctx, in.TaskKey)
	}
	if err := requireOwnerToken(ctx); err != nil {
		return nil, StartRunOut{}, err
	}
	starter, ok := s.cfg.Runs.(RunStarter)
	if !ok {
		return nil, StartRunOut{}, errx.Validation("runs are not available on this server")
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, StartRunOut{}, err
	}
	mode := in.Mode
	if mode == "" {
		mode = "auto"
	}
	v, err := starter.StartRun(ctx, t.ID.Hex(), mode, in.Machine, in.Pipeline)
	if err != nil {
		return nil, StartRunOut{}, err
	}
	return nil, StartRunOut{TaskKey: t.Key, Run: v}, nil
}

// startExecutor is start_run of an orchestrator run; the gate has checked that
// the task is of its project.
func (s *Server) startExecutor(ctx context.Context, key string) (*mcp.CallToolResult, StartRunOut, error) {
	starter, ok := s.cfg.Runs.(ExecutorStarter)
	if !ok {
		return nil, StartRunOut{}, errx.Validation("runs are not available on this server")
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		return nil, StartRunOut{}, err
	}
	if err = s.settleFirst(ctx, t); err != nil {
		return nil, StartRunOut{}, err
	}
	back, err := s.authorFirst(ctx, t, "")
	if err != nil {
		return nil, StartRunOut{}, err
	}
	pass, err := s.mayHandOut(ctx, t, "")
	if err != nil {
		return nil, StartRunOut{}, err
	}
	start := newStart{back: back, settle: pass.Settle}
	if err = s.mayStartNew(ctx, t, start); err != nil {
		return nil, StartRunOut{}, err
	}
	v, err := starter.StartExecutor(ctx, t, func(ctx context.Context) error {
		if err := s.lastLook(ctx, t.ID, "", &pass); err != nil {
			return err
		}
		if err := s.mayStillStart(ctx, t.ID, "", start); err != nil {
			return err
		}
		return s.criticalFirst(ctx, t)
	})
	if err != nil {
		return nil, StartRunOut{}, err
	}
	if err = s.handedOut(context.WithoutCancel(ctx), t, pass); err != nil { // the run is live
		logctx.L(ctx, s.cfg.Logger).Warn("a started run is not recorded as the first hand-out", zap.String("task", t.Key), zap.Error(err))
	}
	return nil, StartRunOut{TaskKey: t.Key, Run: v, Skipped: pass.Note}, nil
}

// isAssistantToken reports whether the call comes from the in-app Task
// Assistant's per-turn token. That token acts on text others wrote
// (prompt injection), so owner-only tools refuse it.
func isAssistantToken(ctx context.Context) bool {
	tok := tokenhandlers.TokenFromContext(ctx)
	// Purpose alone decides: a token's name is set by whoever creates it, so a
	// name match would let any token pass itself off as (or hide from) the
	// assistant check.
	return tok != nil && tok.Purpose == apitoken.PurposeAssistant
}
