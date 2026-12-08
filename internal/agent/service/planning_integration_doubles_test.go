//go:build integration

package service_test

import (
	"context"
	"time"

	"go.temporal.io/sdk/client"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// --- Integration test doubles ---

// integrationTierChecker is a test double for the agent.TierChecker interface.
type integrationTierChecker struct{ allowed bool }

func (t *integrationTierChecker) CanUsePlanning(_ context.Context) (bool, error) {
	return t.allowed, nil
}

// integrationTaskSvc is a test double for the task.Service interface.
type integrationTaskSvc struct{ task *taskmodel.Task }

func (t *integrationTaskSvc) Create(_ context.Context, _ *task.CreateInput) (*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) GetByID(_ context.Context, _ string) (*taskmodel.Task, error) {
	return t.task, nil
}

func (t *integrationTaskSvc) GetByKey(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) List(_ context.Context, _ string) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) ListSubtasks(_ context.Context, _ string) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) Update(_ context.Context, _ string, _ *task.UpdateInput) (*taskmodel.Task, error) {
	return nil, nil
}
func (t *integrationTaskSvc) ReorderSubtask(_ context.Context, _ string, _ int) error { return nil }
func (t *integrationTaskSvc) Delete(_ context.Context, _ string) error                { return nil }
func (t *integrationTaskSvc) AddReference(_ context.Context, _, _, _ string) (*taskmodel.Reference, error) {
	return nil, nil
}
func (t *integrationTaskSvc) RemoveReference(_ context.Context, _, _ string) error { return nil }

// planningIntegPublisher is a test double for the event publisher.
type planningIntegPublisher struct {
	published []*eventmodel.Event
}

func (p *planningIntegPublisher) Publish(_ context.Context, evt *eventmodel.Event) error {
	p.published = append(p.published, evt)
	return nil
}
func (p *planningIntegPublisher) Close() error { return nil }

// integrationTemporalClient wraps the Temporal client for tests.
type integrationTemporalClient struct {
	client.Client
	runID string
}

func (t *integrationTemporalClient) ExecuteWorkflow(_ context.Context, _ client.StartWorkflowOptions, _ interface{}, _ ...interface{}) (client.WorkflowRun, error) { //nolint:gocritic // must match client.Client interface
	return &integrationWorkflowRun{runID: t.runID}, nil
}

type integrationWorkflowRun struct {
	client.WorkflowRun
	runID string
}

func (r *integrationWorkflowRun) GetID() string    { return "int-workflow-id" }
func (r *integrationWorkflowRun) GetRunID() string { return r.runID }

func (t *integrationTaskSvc) SetTag(_ context.Context, _, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) RemoveTag(_ context.Context, _, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) DescriptionHistory(_ context.Context, _ string) ([]*taskmodel.DescriptionChange, error) {
	return nil, nil
}

func (t *integrationTaskSvc) WorkingSet(_ context.Context, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) SubtaskCounts(_ context.Context, _ []string) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (t *integrationTaskSvc) ProjectStepCounts(_ context.Context, _ []string) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (t *integrationTaskSvc) Claim(_ context.Context, _ string, _ time.Duration) (*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) Release(_ context.Context, _ string) (*taskmodel.Task, error) {
	return nil, nil
}

func (t *integrationTaskSvc) RenewClaimFromSession(_ context.Context, _ string) (bool, error) {
	return false, nil
}
