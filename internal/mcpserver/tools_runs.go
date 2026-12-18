// Package mcpserver — tools_runs.go: start_run, the owner's way to hand a
// task to an agent on one of their machines from an MCP client (HERO-284).
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// RunStarter queues a run; implemented by the Runs adapter when the runner
// part is wired (asserted, so Runs fakes in tests need not implement it).
type RunStarter interface {
	StartRun(ctx context.Context, taskID, mode, machine string) (*RunView, error)
}

// StartRunIn is the start_run input.
type StartRunIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12; the task needs the agent tag"`
	Mode    string `json:"mode,omitempty" jsonschema:"auto (default), hands-on or test"`
	Machine string `json:"machine,omitempty" jsonschema:"runner name, e.g. studio; empty = any machine"`
}

// StartRunOut is the queued run.
type StartRunOut struct {
	TaskKey string   `json:"task_key"`
	Run     *RunView `json:"run,omitempty"`
}

func (s *Server) addRunTools() {
	if _, ok := s.cfg.Runs.(RunStarter); !ok {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name:        "start_run",
		Description: "Owner tokens only: start an agent run of a task on one of your paired machines, as the Run button on the task page does. Example: {\"task_key\":\"HERO-12\",\"machine\":\"studio\"}. Watch it with get_task (\"run\").",
	}, s.startRun)
}

// requireOwnerToken lets through only the owner's own access: a browser
// session or a personal token without an area limit. A run token (an agent
// inside a run) and an area-limited token are refused, so an agent cannot
// start other agents on the owner's machines (HERO-284).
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
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, StartRunOut{}, err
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
	v, err := starter.StartRun(ctx, t.ID.Hex(), mode, in.Machine)
	if err != nil {
		return nil, StartRunOut{}, err
	}
	return nil, StartRunOut{TaskKey: t.Key, Run: v}, nil
}

// isAssistantToken reports whether the call comes from the in-app Task
// Assistant's per-turn token. That token acts on text others wrote (HERO-327:
// prompt injection), so owner-only tools refuse it.
func isAssistantToken(ctx context.Context) bool {
	tok := tokenhandlers.TokenFromContext(ctx)
	// Purpose alone decides: a token's name is set by whoever creates it, so a
	// name match would let any token pass itself off as (or hide from) the
	// assistant check.
	return tok != nil && tok.Purpose == apitoken.PurposeAssistant
}
