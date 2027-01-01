package reaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// Starter starts the background work on the waiter's main task queue. Which
// project wants a review is decided there, so a request pays one call.
type Starter struct {
	TC    client.Client
	Queue string
	// Ask notes that the tests of the task have to be planned, before the plan is started,
	// and returns the number of the note: see testtrain.Plans. input is the PlanInput, for
	// Sweeper. nil = nobody plans tests.
	Ask func(ctx context.Context, tenantID string, taskID bson.ObjectID, input string) (int64, error)
}

// HandedOver has the task's last hand-over planned. A plan that runs looks once
// more, so the caller may ask as often as it likes.
func (s *Starter) HandedOver(ctx context.Context, taskID bson.ObjectID) error {
	tid := tenant.MustGet(ctx)
	return s.Plan(ctx, PlanInput{TenantID: tid, TaskID: taskID.Hex(), Person: actor.OwnerOr(ctx, tid)})
}

// HeadWaits has the head of a PR planned that auto-merge found without a review.
func (s *Starter) HeadWaits(ctx context.Context, t *taskmodel.Task, person string, h Head) error {
	if person == "" {
		person = t.TenantID
	}
	return s.Plan(ctx, PlanInput{TenantID: t.TenantID, TaskID: t.ID.Hex(), Person: person, Head: &h})
}

// Plan starts the plan that in asks for, or has the one that runs look once more. It does
// so also when the note about the tests fails.
func (s *Starter) Plan(ctx context.Context, in PlanInput) error {
	var noted error
	if s.Ask != nil {
		id, err := bson.ObjectIDFromHex(in.TaskID)
		if err != nil {
			return fmt.Errorf("start the review plan of %q: %w", in.TaskID, err)
		}
		input, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("write down the review plan of %q: %w", in.TaskID, err)
		}
		in.Asked, noted = s.Ask(ctx, in.TenantID, id, string(input))
	}
	return errors.Join(noted, s.Resume(ctx, in))
}

// Resume is Plan for what is noted already. One that runs is told too: it may wait for the
// money of an epic and not know of the note.
func (s *Starter) Resume(ctx context.Context, in PlanInput) error {
	opts := client.StartWorkflowOptions{ID: "reaction-plan-" + in.TaskID, TaskQueue: s.Queue}
	if _, err := s.TC.SignalWithStartWorkflow(ctx, opts.ID, planSignal, in, opts, PlanWorkflowName, in); err != nil {
		return fmt.Errorf("start the review plan: %w", err)
	}
	return nil
}

// Launch starts the workflow of a record; one that runs stays, and has the launch signal.
func (s *Starter) Launch(ctx context.Context, r *Record) error {
	name := WorkflowName
	if r.Review == tasktier.ReviewCodex {
		name = CodexWorkflowName
	}
	opts := client.StartWorkflowOptions{ID: WorkflowID(r.ID), TaskQueue: s.Queue}
	_, err := s.TC.SignalWithStartWorkflow(ctx, opts.ID, launchSignal, nil, opts, name, Input{TenantID: r.TenantID, ID: r.ID.Hex(), Renewals: r.Renewals})
	if err != nil {
		return fmt.Errorf("start the review workflow: %w", err)
	}
	return nil
}
