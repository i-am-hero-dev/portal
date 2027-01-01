package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/providers/codex"
	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// agentsGone: an agent can outlive its keeper, in its container or in the Codex daemon.
// It removes the exited containers of a session, so call it for ended runs only.
func agentsGone(ctx context.Context, data, run string, rows []host.Record, log *zap.Logger) bool {
	for i := range rows {
		var err error
		switch spec := &rows[i].Spec; {
		case spec.Options["pipeline"] == model.CodexPipeline:
			err = codexTurnOver(ctx, data, run, &rows[i])
		case spec.Options["backend"] == SandboxDocker:
			err = removeIdleBox(ctx, spec.ID)
		}
		if err != nil {
			log.Info("the keeper of an ended run stays", zap.String("run", run), zap.Error(err))
			return false
		}
	}
	return true
}

var errAgentWorks = errors.New("its agent may still work")

// removeIdleBox removes the container of a session unless an agent runs in it.
func removeIdleBox(ctx context.Context, id string) error {
	engine := transport.Engine{}
	if err := engine.RemoveIdleKeptSandbox(ctx, id); err != nil {
		return err
	}
	// The labels of the agents library; it keeps a box whose agent runs and says nothing.
	left, err := engine.ListContainers(ctx, map[string]string{sandboxLabel: "kept-" + strings.ToLower(id), "cag.role": "agent"})
	if err == nil && len(left) > 0 {
		return errAgentWorks
	}
	return err
}

// codexTurnOver asks the daemon of an interrupted turn whether it still runs.
func codexTurnOver(ctx context.Context, data, run string, row *host.Record) error {
	if row.Recovery == nil || !row.Recovery.Active {
		return nil
	}
	socket, err := codexSocket(data, row.Spec.Options["daemon"])
	if err != nil {
		return err
	}
	err = probeDaemon(ctx, socket)
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, os.ErrNotExist) {
		return nil // a thread is never resumed on another daemon
	}
	if err != nil {
		return err
	}
	// The thread is saved before the first turn starts.
	thread, err := os.ReadFile(filepath.Join(keeperBase(data, run), "thread"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || len(thread) == 0 {
		return errors.Join(errAgentWorks, err)
	}
	s, err := codex.Open(codex.Config{ID: row.Spec.ID, Socket: socket, Cwd: row.Spec.WorkDir, ThreadID: string(thread), ApprovalPolicy: "on-request", Sandbox: "read-only"})
	if err != nil {
		return err
	}
	defer s.Detach()
	if err = s.Attach(ctx); err != nil {
		return err
	}
	if s.State() != agent.StateLive {
		return errAgentWorks
	}
	return nil
}
