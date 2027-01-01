package tierdiff

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Starter starts the recording workflow when a task is handed over for
// review. It implements task.ReviewHook, for the hub's task service and the
// waiter's alike: a task reaches review from both (the owner's or an agent's
// move in the hub, the auto-merge moving it after a merge in the waiter).
type Starter struct {
	tc    client.Client
	queue string
	tiers StarterTiers
	log   *zap.Logger
}

// StarterTiers is what the Starter needs of the tier service: the activity's
// Tiers plus the cheap read of a project's tier gates switch.
type StarterTiers interface {
	Tiers
	GatesOnForProject(ctx context.Context, projectID bson.ObjectID) (bool, error)
}

// NewStarter is a Starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string, tiers StarterTiers) *Starter {
	return &Starter{tc: tc, queue: queue, tiers: tiers, log: zap.NewNop()}
}

// WithLogger sets the logger the Starter reports a skipped mark with.
func (s *Starter) WithLogger(l *zap.Logger) *Starter {
	s.log = l
	return s
}

// BeforeReview is run before the move to review is stored: it stages the
// pending actual of this hand-over (a fresh generation), so a close attempt
// that races with the move already sees a tier that is not known yet. A
// project with no tier needs nothing.
//
// Only a project whose tier gates are on can be refused by it: the mark exists
// to keep the close gate shut, and with the switch off nothing is gated, so a
// failure to write it (a tier store hiccup) must not stop a hand-over, least of
// all the waiter's move after a merge that already happened. It is logged and
// the move goes through, as it did before tiers existed. When the switch itself
// cannot be read the answer is unknown, so the gate is kept and the move is
// refused.
func (s *Starter) BeforeReview(ctx context.Context, t *taskmodel.Task) error {
	on, err := s.tiers.GatesOnForProject(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("read the tier gates switch: %w", err)
	}
	if err = s.markPending(ctx, t); err != nil {
		if on {
			return err
		}
		logctx.L(ctx, s.log).Warn("tier gates off: the hand-over was not marked pending, the move goes on", zap.String("task", t.Key), zap.Error(err))
	}
	return nil
}

// markPending stages the pending actual of a new hand-over generation on the
// task. It writes nothing: the task storage stores the mark in the same update
// as the move to review, so a move that fails to be stored leaves the earlier
// actual as it was, and no pending mark with no read behind it.
func (s *Starter) markPending(ctx context.Context, t *taskmodel.Task) error {
	applies, err := s.tiers.Applies(ctx, t)
	if err != nil {
		return fmt.Errorf("check tier applies: %w", err)
	}
	if !applies {
		return nil
	}
	if err = s.tiers.StagePending(ctx, t, bson.NewObjectID().Hex()); err != nil {
		return fmt.Errorf("stage the pending actual tier: %w", err)
	}
	return nil
}

// OnReview starts the read of the hand-over BeforeReview marked, after the
// move is stored; it does not wait for it. If the workflow cannot be started
// the hand-over is recorded as unavailable right away: a person then decides,
// and the task is not left pending for good.
func (s *Starter) OnReview(ctx context.Context, t *taskmodel.Task) error {
	if t.Tier == nil || t.Tier.Actual.State != tasktier.StatePending || t.Tier.Actual.Gen == "" {
		return nil // nothing was marked: the project has no tier
	}
	gen := t.Tier.Actual.Gen
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: t.ID.Hex(), Gen: gen}
	_, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "tierdiff-" + in.TaskID + "-" + gen, TaskQueue: s.queue}, WorkflowName, in)
	if err == nil {
		return nil
	}
	if _, rerr := s.tiers.RecordDiff(ctx, t, gen, tasktier.Diff{Unavailable: "the read of the diff could not be started"}, "the read could not be started"); rerr != nil {
		return fmt.Errorf("start tier diff workflow: %w (and recording it unavailable failed: %v)", err, rerr)
	}
	return fmt.Errorf("start tier diff workflow: %w", err)
}
