//go:build night

package runnercli

import (
	"context"
	"time"

	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// testPoll: the tests do not wait for the runner's own 2 s.
const testPoll = 100 * time.Millisecond

type onlineMachine struct{}

func (onlineMachine) FindByID(_ context.Context, id bson.ObjectID) (*model.Runner, error) {
	now := utc.Now()
	return &model.Runner{ID: id, LastSeenAt: &now}, nil
}

type alwaysAvailable struct{}

func (alwaysAvailable) Available(context.Context, *taskmodel.Task) (bool, error) { return true, nil }

type quietWorkflows struct{}

func (quietWorkflows) StartRun(context.Context, *model.Run) error { return nil }
func (quietWorkflows) Signal(context.Context, *model.Run) error   { return nil }

type freshTokens struct{}

func (freshTokens) MintRun(context.Context, *apitoken.RunTokenInput) (string, time.Time, error) {
	return "planted-second-token-4711", utc.Now().Add(time.Hour), nil
}
func (freshTokens) MintOrchestrator(context.Context, *apitoken.OrchestratorTokenInput) (string, time.Time, error) {
	return "planted-second-token-4711", utc.Now().Add(time.Hour), nil
}
func (freshTokens) RevokeRun(context.Context, string, string) error { return nil }

// The pool may also host healthy runs with long journals. Capture the
// selected run at open and restore its normal waits before SIGCONT.
func (e *sendEnv) configureWaits(pool *keeperPool) {
	id := e.run.ID.Hex()
	if wait := e.restoreWait; wait > 0 {
		pool.tuneRestore = func(run string, cfg *client.SessionConfig) {
			if run == id {
				cfg.InterruptWait = wait
			}
		}
	}
	if !e.unresponsive.Load() && !e.fastReopen && e.retryTick == nil {
		return
	}
	pool.waitOverride = func(run string) keeperWaits {
		w := normalKeeperWaits()
		if run != id {
			return w
		}
		w.retryTick = e.retryTick
		if e.unresponsive.Load() {
			w.attach, w.signal, w.exitPoll = 400*time.Millisecond, 150*time.Millisecond, 2*time.Millisecond
			w.retry = 100 * time.Millisecond
		} else if e.fastReopen {
			// Keep exponential backoff even if the hub keeps refusing resume.
			w.retry = 10 * time.Millisecond
		}
		return w
	}
}
