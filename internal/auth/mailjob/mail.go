// Package mailjob queues sign-in mail for the waiter without exposing the
// recipient or the login credential in Temporal history.
package mailjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/logctx"
)

// WorkflowName also identifies sign-in delivery failures in admin health.
const WorkflowName = "auth.magic_link_email"

const (
	sendActivity = "auth.send_magic_link_email"
	purpose      = "magic-link-email"
	delivered    = "delivered"
	mailTTL      = 5 * time.Minute
)

type message struct {
	To, Subject, Body string
}

// Sender encrypts the short-lived email and queues a workflow with its ID.
type Sender struct {
	cache *redis.Client
	keys  *crypto.Keyring
	tc    client.Client
	queue string
}

var _ auth.EmailSender = (*Sender)(nil)

func NewSender(cache *redis.Client, keys *crypto.Keyring, tc client.Client, queue string) *Sender {
	if cache == nil || keys == nil || tc == nil {
		return nil
	}
	return &Sender{cache: cache, keys: keys, tc: tc, queue: queue}
}

func mailKey(id string) string { return "auth:magic-link-mail:" + id }

func (s *Sender) Send(ctx context.Context, to, subject, body string) error {
	if err := s.enqueue(ctx, to, subject, body); err != nil {
		return errors.Join(auth.ErrMagicLinkDeliveryUnavailable, err)
	}
	return nil
}

func (s *Sender) enqueue(ctx context.Context, to, subject, body string) error {
	id := bson.NewObjectID().Hex()
	key := mailKey(id)
	raw, err := json.Marshal(message{To: to, Subject: subject, Body: body})
	if err != nil {
		return fmt.Errorf("encode sign-in mail: %w", err)
	}
	sealed, err := s.keys.Seal(string(raw), purpose, key)
	if err != nil {
		return fmt.Errorf("seal sign-in mail: %w", err)
	}
	if err = s.cache.Set(ctx, key, sealed, mailTTL).Err(); err != nil {
		return fmt.Errorf("store sign-in mail: %w", err)
	}
	_, err = s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "magic-link-email-" + id, TaskQueue: s.queue, WorkflowExecutionTimeout: mailTTL,
	}, WorkflowName, id)
	if err != nil {
		return fmt.Errorf("queue sign-in mail: %w", err)
	}
	return nil
}

func deliver(ctx workflow.Context, id string) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 5 * time.Second, MaximumAttempts: 3,
		},
	})
	// The failed workflow remains visible to the admin sampler, including
	// execution timeouts when the waiter did not pick up the job.
	return workflow.ExecuteActivity(ctx, sendActivity, id).Get(ctx, nil)
}

// Register installs the workflow and its bounded, retryable SMTP activity.
func Register(w worker.Worker, cache *redis.Client, keys *crypto.Keyring, smtp auth.EmailSender, log *zap.Logger) {
	w.RegisterWorkflowWithOptions(deliver, workflow.RegisterOptions{Name: WorkflowName})
	a := delivery{cache: cache, keys: keys, smtp: smtp, log: log}
	w.RegisterActivityWithOptions(a.send, activity.RegisterOptions{Name: sendActivity})
}

type delivery struct {
	cache *redis.Client
	keys  *crypto.Keyring
	smtp  auth.EmailSender
	log   *zap.Logger
}

func (a delivery) send(ctx context.Context, id string) error {
	key := mailKey(id)
	sealed, err := a.cache.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return temporal.NewNonRetryableApplicationError("sign-in mail expired", "expired", nil)
	}
	if err != nil {
		return errors.New("sign-in mail storage unavailable")
	}
	if sealed == delivered {
		return nil // a completed attempt lost its Temporal acknowledgement
	}
	plain, err := a.keys.Open(sealed, purpose, key)
	if err != nil {
		return temporal.NewNonRetryableApplicationError("cannot open sign-in mail", "invalid_payload", nil)
	}
	var mail message
	if err := json.Unmarshal([]byte(plain), &mail); err != nil {
		return temporal.NewNonRetryableApplicationError("invalid sign-in mail", "invalid_payload", nil)
	}
	if err := a.smtp.Send(ctx, mail.To, mail.Subject, mail.Body); err != nil {
		return errors.New("sign-in mail delivery failed")
	}
	// The send succeeded. A cleanup outage must not trigger another SMTP
	// send. The encrypted record expires on its own in that case.
	receiptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err := a.cache.Set(receiptCtx, key, delivered, mailTTL).Err(); err != nil {
		logctx.L(ctx, a.log).Warn("failed to store sign-in mail receipt", zap.String("job", id))
	}
	return nil
}
