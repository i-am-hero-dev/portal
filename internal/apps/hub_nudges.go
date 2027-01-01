package apps

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	orchstore "iamhero.dev/internal/orchestrator/storage"
	orchtemporal "iamhero.dev/internal/orchestrator/temporal"
	runnermodel "iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// hubNudges tells the waiter's orchestrator workflows that something happened
// in the hub. Without Temporal n is nil: no run starts by itself then.
type hubNudges struct {
	n    *orchtemporal.Nudges
	runs runProjects
}

// runProjects says which project a run that the orchestrator started works for.
type runProjects interface {
	ProjectOf(ctx context.Context, runID bson.ObjectID) (bson.ObjectID, bool, error)
}

func newNudges(ses *mg.Session, tc client.Client, cfg *config.Config, log *zap.Logger) hubNudges {
	if tc == nil {
		return hubNudges{}
	}
	store := orchstore.New(ses)
	return hubNudges{&orchtemporal.Nudges{Orchestrators: store, Temporal: tc, Queue: cfg.Temporal.TaskQueue, Log: log.Named("orchestrator")}, store}
}

func (h hubNudges) publisher(p event.Publisher) event.Publisher {
	if h.n == nil {
		return p
	}
	return h.n.Publisher(p)
}

func (h hubNudges) onTurnEnd(events *eventsvc.Service) {
	if h.n != nil {
		events.OnTurnEnd(h.n.Session)
	}
}

func (h hubNudges) onRunnerBack(runners *runnersvc.Service) {
	if h.n != nil {
		runners.OnBack(h.n.Tenant)
	}
}

// priced has the project that pays for the run look at its day budgets. The run
// itself may end much later, when the day is over.
func (h hubNudges) priced(ctx context.Context, r *runnermodel.Run) {
	if h.n == nil {
		return
	}
	ctx = tenant.Set(ctx, r.TenantID)
	of, paid := r.ReviewPaidBy(), true
	if of.IsZero() {
		var err error
		if of, paid, err = h.runs.ProjectOf(ctx, r.ID); err != nil {
			logctx.L(ctx, h.n.Log).Warn("nobody looks at the day budget after a price", zap.String("run", r.ID.Hex()), zap.Error(err))
		}
	}
	if paid && !of.IsZero() {
		h.n.Project(ctx, of)
	}
}
