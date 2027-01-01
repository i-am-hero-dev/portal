package testjob

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/service"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const workflowName = "push.test"
const activityName = "push.test_send"
const finishActivity = "push.test_result"

type Input struct {
	TenantID string
	UserID   string
	Key      string
}

type Result struct {
	Sent   int    `json:"sent"`
	Gone   int    `json:"gone"`
	Failed int    `json:"failed"`
	Error  string `json:"error,omitempty"`
	// At is when the test ended.
	At time.Time `json:"at"`
}

// Bad reports that no device got the push.
func (r Result) Bad() bool { return r.Error != "" || r.Sent == 0 }

// Line says the result in one sentence.
func (r Result) Line() string {
	if r.Error != "" {
		return r.Error
	}
	out := fmt.Sprintf("Sent to %d devices", r.Sent)
	switch r.Sent {
	case 0:
		out = "No device got it"
	case 1:
		out = "Sent to 1 device"
	}
	if r.Failed > 0 {
		out += fmt.Sprintf(", %d failed", r.Failed)
	}
	if r.Gone > 0 {
		out += fmt.Sprintf(", %d expired and removed", r.Gone)
	}
	return out + "."
}

type Starter struct {
	Client  client.Client
	Queue   string
	Results settingscheck.Results
}

func jobID(in Input) string { return "push-test-" + in.TenantID + "-" + in.UserID + "-" + in.Key }

func lastID(tenantID, userID string) string { return "push-test-last-" + tenantID + "-" + userID }

func pendingID(tenantID, userID string) string { return "push-test-pending-" + tenantID + "-" + userID }

// timeout bounds one test.
const timeout = 3 * time.Minute

// Start queues a test and remembers it, so a reloaded page can wait for it.
func (s Starter) Start(ctx context.Context, in Input) error {
	if err := s.Results.Save(ctx, pendingID(in.TenantID, in.UserID), in.Key); err != nil {
		return err
	}
	_, err := s.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: jobID(in), TaskQueue: s.Queue, WorkflowExecutionTimeout: timeout,
	}, workflowName, in)
	return err
}

func (s Starter) Status(ctx context.Context, in Input) (Result, bool, error) {
	var res Result
	found, err := s.Results.Load(ctx, jobID(in), &res)
	return res, found, err
}

// Pending returns the key of the user's test that still runs, "" when none.
func (s Starter) Pending(ctx context.Context, tenantID, userID string) (string, error) {
	var key string
	found, err := s.Results.Load(ctx, pendingID(tenantID, userID), &key)
	if err != nil || !found {
		return "", err
	}
	id, err := bson.ObjectIDFromHex(key) // the key carries its start time
	if err != nil || utc.Now().Sub(id.Timestamp()) > timeout {
		return "", nil //nolint:nilerr // a key of another shape is nobody's test
	}
	_, done, err := s.Status(ctx, Input{TenantID: tenantID, UserID: userID, Key: key})
	if err != nil || done {
		return "", err
	}
	return key, nil
}

// Last returns the user's newest finished test, false when there is none.
func (s Starter) Last(ctx context.Context, tenantID, userID string) (Result, bool, error) {
	var res Result
	found, err := s.Results.Load(ctx, lastID(tenantID, userID), &res)
	return res, found, err
}

func run(ctx workflow.Context, in Input) (Result, error) {
	var out Result
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		// Sending may succeed on some devices before a worker stops.
		// A whole-activity retry would resend to those devices.
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1},
	})
	if err := workflow.ExecuteActivity(ctx, activityName, in).Get(ctx, &out); err != nil {
		out = Result{Error: "Push test failed."}
	}
	finish := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	err := workflow.ExecuteActivity(finish, finishActivity, in, out).Get(finish, nil)
	return out, err
}

type Sender interface {
	SendTest(context.Context, string) (service.Result, error)
}

func Register(w worker.Worker, sender Sender, pub event.Publisher, results settingscheck.Results) {
	w.RegisterWorkflowWithOptions(run, workflow.RegisterOptions{Name: workflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
		if in.TenantID == "" || in.UserID == "" {
			return Result{}, temporal.NewNonRetryableApplicationError("invalid push test", "BadInput", nil)
		}
		ctx = tenant.Set(ctx, in.TenantID)
		res, err := sender.SendTest(ctx, in.UserID)
		out := Result{Sent: res.Sent, Gone: res.Gone, Failed: res.Failed}
		switch {
		case errors.Is(err, push.ErrNoDevices):
			out.Error = "No devices are registered."
		case err != nil:
			out.Error = "Push test failed."
		}
		return out, nil
	}, activity.RegisterOptions{Name: activityName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input, out Result) error {
		return finishTest(ctx, in, out, pub, results)
	}, activity.RegisterOptions{Name: finishActivity})
}

func finishTest(ctx context.Context, in Input, out Result, pub event.Publisher, results settingscheck.Results) error {
	out.At = utc.Now()
	if err := results.Save(ctx, jobID(in), out); err != nil {
		return err
	}
	if err := results.SaveLast(ctx, lastID(in.TenantID, in.UserID), out); err != nil {
		return err
	}
	if pub == nil {
		return nil
	}
	evt, err := eventmodel.NewEvent(live.SettingsTestReadyTopic, in.TenantID, "push", map[string]string{"key": in.Key})
	if err != nil {
		return fmt.Errorf("encode push test result: %w", err)
	}
	if err = pub.Publish(tenant.Set(ctx, in.TenantID), evt); err != nil {
		return fmt.Errorf("publish push test result: %w", err)
	}
	return nil
}
