package ghinstall

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

const (
	verificationWorkflow = "github.install.verify"
	verificationPurpose  = "github-install-oauth"
	verificationTTL      = 10 * time.Minute
	verificationDeadline = 4 * time.Minute
	verificationPending  = "pending"
	verificationBound    = "bound"
	verificationFailed   = "failed"
)

type Verification struct {
	ID      string
	State   string
	Waiting time.Duration
	Err     error
}

type verificationInput struct {
	ID             string
	Tenant         string
	Person         string
	InstallationID int64
}

func (in verificationInput) key() string {
	return "github:install:" + in.Tenant + ":" + in.Person + ":" + in.ID
}

type Jobs struct {
	cache *redis.Client
	keys  *crypto.Keyring
	tc    client.Client
	queue string
	log   *zap.Logger
}

func NewJobs(cache *redis.Client, keys *crypto.Keyring, tc client.Client, queue string, log *zap.Logger) *Jobs {
	return &Jobs{cache: cache, keys: keys, tc: tc, queue: queue, log: log}
}

func identity(ctx context.Context, id string) (verificationInput, error) {
	tid, person := tenant.Get(ctx), actor.Person(ctx)
	if tid == "" || person == "" {
		return verificationInput{}, errx.Forbidden("GitHub App verification requires a browser session")
	}
	return verificationInput{ID: id, Tenant: tid, Person: person}, nil
}

// Begin queues verification after the callback has checked its browser state.
// The encrypted one-time code is kept only in Redis, outside workflow history.
func (j *Jobs) Begin(ctx context.Context, id int64, code string) (string, error) {
	if j.keys == nil || j.tc == nil {
		return "", ErrNotConfigured
	}
	in, err := identity(ctx, bson.NewObjectID().Hex())
	if err != nil {
		return "", err
	}
	in.InstallationID = id
	key := in.key()
	sealed, err := j.keys.Seal(code, verificationPurpose, key)
	if err != nil {
		return "", fmt.Errorf("seal installation verification: %w", err)
	}
	_, err = j.cache.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, key, verificationPending, verificationTTL)
		p.Set(ctx, key+":code", sealed, verificationDeadline)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("store installation verification: %w", err)
	}
	_, err = j.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "github-install-" + in.ID, TaskQueue: j.queue, WorkflowExecutionTimeout: verificationDeadline,
	}, verificationWorkflow, in)
	if err != nil {
		return "", fmt.Errorf("start installation verification: %w", err)
	}
	return in.ID, nil
}

func (j *Jobs) Status(ctx context.Context, id string) (Verification, error) {
	if _, err := bson.ObjectIDFromHex(id); err != nil {
		return Verification{}, errx.NotFound("verification not found")
	}
	in, err := identity(ctx, id)
	if err != nil {
		return Verification{}, err
	}
	pipe := j.cache.TxPipeline()
	stateCmd := pipe.Get(ctx, in.key())
	ttlCmd := pipe.PTTL(ctx, in.key())
	_, err = pipe.Exec(ctx)
	state := stateCmd.Val()
	if state == verificationPending && ttlCmd.Val() <= verificationTTL-verificationDeadline {
		state = verificationFailed
	}
	if errors.Is(err, redis.Nil) {
		return Verification{}, errx.NotFound("verification not found or expired")
	}
	if err != nil {
		return Verification{}, fmt.Errorf("read installation verification: %w", err)
	}
	result := Verification{ID: id, State: state, Waiting: verificationTTL - ttlCmd.Val()}
	switch state {
	case "no_access":
		result.Err = ErrNoAccess
	case "not_admin":
		result.Err = ErrNotAdmin
	case "already_bound":
		result.Err = ErrAlreadyBound
	case "bad_code":
		result.Err = ErrBadCode
	}
	return result, nil
}

func (j *Jobs) verify(ctx context.Context, in verificationInput, binder *Service) error {
	key := in.key()
	code, err := j.cache.GetDel(ctx, key+":code").Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("consume installation verification: %w", err)
	}
	state := verificationFailed
	if err == nil {
		plain, openErr := j.keys.Open(code, verificationPurpose, key)
		if openErr == nil {
			verifyCtx, cancel := context.WithTimeout(actor.WithOwner(tenant.Set(ctx, in.Tenant), in.Person), time.Minute)
			_, bindErr := binder.Bind(verifyCtx, in.InstallationID, plain)
			cancel()
			switch {
			case bindErr == nil:
				state = verificationBound
			case errors.Is(bindErr, ErrNoAccess):
				state = "no_access"
			case errors.Is(bindErr, ErrNotAdmin):
				state = "not_admin"
			case errors.Is(bindErr, ErrAlreadyBound):
				state = "already_bound"
			case errors.Is(bindErr, ErrBadCode):
				state = "bad_code"
			}
		}
	}
	if state == verificationFailed {
		// Provider responses may contain sensitive material. Store only a
		// generic terminal result and log only the local verification ID.
		logctx.L(ctx, j.log).Warn("GitHub installation verification failed", zap.String("verification", in.ID))
	}
	if err := j.cache.Set(ctx, key, state, verificationTTL).Err(); err != nil {
		return fmt.Errorf("finish installation verification: %w", err)
	}
	return nil
}
