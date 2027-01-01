package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/safehttp"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// DeliveryWorkflow takes ids only. It and its activities have names of their
// own: during a deploy an older waiter works on the same queue, and must not
// take a delivery without a body and send it empty.
const DeliveryWorkflow = "webhook.deliver_stored"
const deliveryAttempt = "webhook.attempt_stored"
const deliveryOutcome = "webhook.outcome_stored"

// The names of the kind that carried the body. Deliveries queued by a hub from
// before the change still end; these and DeliveryInput.LegacyBody can go once
// that hub is replaced.
const (
	legacyWorkflow = "webhook.deliver"
	legacyAttempt  = "webhook.attempt"
	legacyOutcome  = "webhook.outcome"
)

// deliveryTimeout bounds one delivery with its retries.
const deliveryTimeout = 2 * time.Minute

// DeliveryInput names a delivery. It is stored in Temporal's history, so it
// holds no task text; the body is read from MongoDB (SaveBody).
type DeliveryInput struct {
	TenantID       string
	SubscriptionID string
	EventType      string
	DeliveryID     string
	LegacyBody     json.RawMessage `json:"Body,omitempty"`
}

type DeliveryResult struct {
	Status string
	Failed bool
	At     time.Time
}

type DeliveryStarter interface {
	StartDelivery(context.Context, DeliveryInput) error
}

type TemporalDelivery struct {
	Client client.Client
	Queue  string
}

func deliveryWorkflowID(in DeliveryInput) string {
	return "webhook-delivery-" + in.TenantID + "-" + in.SubscriptionID + "-" + in.DeliveryID
}

func (s TemporalDelivery) StartDelivery(ctx context.Context, in DeliveryInput) error {
	_, err := s.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       deliveryWorkflowID(in),
		TaskQueue:                s.Queue,
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		WorkflowExecutionTimeout: deliveryTimeout,
	}, DeliveryWorkflow, in)
	var duplicate *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &duplicate) {
		return nil
	}
	return err
}

// runDelivery sends a delivery and records how it went.
func runDelivery(ctx workflow.Context, in DeliveryInput) (DeliveryResult, error) {
	return deliver(ctx, in, deliveryAttempt, deliveryOutcome)
}

// runLegacyDelivery is the same with the activity names its history has.
func runLegacyDelivery(ctx workflow.Context, in DeliveryInput) (DeliveryResult, error) {
	return deliver(ctx, in, legacyAttempt, legacyOutcome)
}

func deliver(ctx workflow.Context, in DeliveryInput, attempt, outcome string) (DeliveryResult, error) {
	attemptCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 15 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			MaximumAttempts: 3, InitialInterval: time.Second, BackoffCoefficient: 4,
		},
	})
	result := DeliveryResult{Status: "delivered " + in.EventType}
	if err := workflow.ExecuteActivity(attemptCtx, attempt, in).Get(attemptCtx, nil); err != nil {
		var appErr *temporal.ApplicationError
		if errors.As(err, &appErr) {
			result.Status = "failed: " + appErr.Message()
		} else {
			result.Status = "failed: delivery attempt did not complete"
		}
		result.Failed = true
	}
	recordCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	if err := workflow.ExecuteActivity(recordCtx, outcome, in, result).Get(recordCtx, nil); err != nil {
		return result, err
	}
	return result, nil
}

// deliveryRegistry is the part of a worker the delivery needs.
type deliveryRegistry interface {
	RegisterWorkflowWithOptions(w any, options workflow.RegisterOptions)
	RegisterActivityWithOptions(a any, options activity.RegisterOptions)
}

// RegisterDelivery wires outbound network calls on the waiter.
func RegisterDelivery(w deliveryRegistry, store *Storage, keys *crypto.Keyring, results settingscheck.Results, pub event.Publisher, log *zap.Logger) {
	s := &Service{store: store, keys: keys, http: safehttp.NewClient(10 * time.Second), log: log, testResults: results}
	s.registerDelivery(w, pub)
}

func (s *Service) registerDelivery(w deliveryRegistry, pub event.Publisher) {
	finish := func(ctx context.Context, in DeliveryInput, result DeliveryResult) error {
		return s.finishDelivery(ctx, pub, in, result)
	}
	w.RegisterWorkflowWithOptions(runDelivery, workflow.RegisterOptions{Name: DeliveryWorkflow})
	w.RegisterActivityWithOptions(s.attemptDelivery, activity.RegisterOptions{Name: deliveryAttempt})
	w.RegisterActivityWithOptions(finish, activity.RegisterOptions{Name: deliveryOutcome})
	w.RegisterWorkflowWithOptions(runLegacyDelivery, workflow.RegisterOptions{Name: legacyWorkflow})
	w.RegisterActivityWithOptions(s.attemptDelivery, activity.RegisterOptions{Name: legacyAttempt})
	w.RegisterActivityWithOptions(finish, activity.RegisterOptions{Name: legacyOutcome})
}

func (s *Service) attemptDelivery(ctx context.Context, in DeliveryInput) error {
	id, err := bson.ObjectIDFromHex(in.SubscriptionID)
	if err != nil || in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("invalid webhook delivery", "BadInput", err)
	}
	sub, err := s.store.FindSubscription(tenant.Set(ctx, in.TenantID), id)
	if errors.Is(err, ErrNotFound) {
		return temporal.NewNonRetryableApplicationError("subscription removed", "Removed", err)
	}
	if err != nil {
		return err
	}
	if !sub.Enabled && in.EventType != "ping" {
		return temporal.NewNonRetryableApplicationError("subscription disabled", "Disabled", nil)
	}
	secret, err := s.keys.Open(sub.SecretEnc, PurposeWebhookSecret, sub.ID.Hex())
	if err != nil {
		return temporal.NewNonRetryableApplicationError("cannot decrypt webhook secret", "BadSecret", err)
	}
	body := []byte(in.LegacyBody)
	if len(body) == 0 {
		body, err = s.store.Body(ctx, in)
	}
	if errors.Is(err, errNoBody) {
		return temporal.NewNonRetryableApplicationError(errNoBody.Error(), "NoBody", err)
	}
	if err != nil {
		return err
	}
	return s.post(ctx, sub.URL, secret, in.EventType, in.DeliveryID, body)
}

func (s *Service) finishDelivery(ctx context.Context, pub event.Publisher, in DeliveryInput, result DeliveryResult) error {
	id, err := bson.ObjectIDFromHex(in.SubscriptionID)
	if err != nil || in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("invalid webhook delivery", "BadInput", err)
	}
	ctx = tenant.Set(ctx, in.TenantID)
	if err := s.store.SaveDeliveryOutcome(ctx, id, in.DeliveryID, result.Status, result.Failed); err != nil {
		return err
	}
	if err := s.store.DropBody(ctx, in); err != nil {
		return err
	}
	if in.EventType != "ping" || s.testResults.Redis == nil {
		s.announceDelivery(ctx, pub, in)
		return nil
	}
	result.At = utc.Now()
	if err := s.testResults.Save(ctx, deliveryWorkflowID(in), result); err != nil {
		return err
	}
	if err := s.store.EndTest(ctx, id, in.DeliveryID); err != nil {
		return err
	}
	s.announceDelivery(ctx, pub, in)
	return publish(ctx, pub, live.SettingsTestReadyTopic, in.TenantID, "key", in.DeliveryID)
}

// announceDelivery refreshes the list on open pages, so it comes after all that
// the list shows is stored. A lost push only delays an open page.
func (s *Service) announceDelivery(ctx context.Context, pub event.Publisher, in DeliveryInput) {
	if err := publish(ctx, pub, live.SettingsListTopic, in.TenantID, "list", live.ListWebhooks); err != nil {
		logctx.L(ctx, s.log).Warn("announce webhook delivery", zap.Error(err))
	}
}

// publish wakes open pages; it does nothing without a publisher.
func publish(ctx context.Context, pub event.Publisher, topic, tenantID, field, value string) error {
	if pub == nil {
		return nil
	}
	evt, err := eventmodel.NewEvent(topic, tenantID, "webhook", map[string]string{field: value})
	if err != nil {
		return fmt.Errorf("encode %s: %w", topic, err)
	}
	if err := pub.Publish(ctx, evt); err != nil {
		return fmt.Errorf("publish %s: %w", topic, err)
	}
	return nil
}
