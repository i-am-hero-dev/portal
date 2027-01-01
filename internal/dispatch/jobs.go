package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.temporal.io/sdk/client"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	workflowName     = "dispatch.sessions"
	dispatchDeadline = 5 * time.Minute
	Pending          = "pending"
	Failed           = "failed"
	Completed        = "completed"
)

// Job is the stored dispatch state returned by HTTP and MCP status calls.
type Job struct {
	ID          bson.ObjectID `bson:"_id" json:"id"`
	TenantID    string        `bson:"tenantID" json:"-"`
	Owner       string        `bson:"owner" json:"-"`
	State       string        `bson:"state" json:"state"`
	Result      *Result       `bson:"result,omitempty" json:"result,omitempty"`
	SubmittedAt time.Time     `bson:"submittedAt" json:"-"`
	ExpireAt    time.Time     `bson:"expireAt" json:"-"`
}

type Input struct {
	ID          bson.ObjectID
	TenantID    string
	Actor       actor.Actor
	Person      string // whose sessions it may write to; "" = the tenant's person
	Scope       *areascope.Scope
	Focus       string
	Instruction string
	// Project limits the dispatch to the sessions that work in it; the zero
	// id (the owner's web form) means all of the person's sessions.
	Project bson.ObjectID
}

func (in *Input) context(ctx context.Context) context.Context {
	ctx = tenant.Set(ctx, in.TenantID)
	ctx = actor.WithOwner(actor.Set(ctx, in.Actor), in.Person)
	ctx = areascope.With(ctx, in.Scope)
	return areascope.WithFocus(ctx, in.Focus)
}

// JobService is the hub-side start/status contract. Only the workflow
// executes the model and sends messages.
type JobService interface {
	Start(ctx context.Context, instruction string, project bson.ObjectID) (*Job, error)
	Status(context.Context, string) (*Job, error)
}

type Jobs struct {
	store *mongo.Collection
	tc    client.Client
	queue string
}

func NewJobs(ses *mg.Session, tc client.Client, queue string) *Jobs {
	return &Jobs{store: ses.Collection("session_dispatches"), tc: tc, queue: queue}
}

func (j *Jobs) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, j.store, []mongo.IndexModel{{
		Keys: bson.D{{Key: "expireAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0),
	}})
	return err
}

func (j *Jobs) Start(ctx context.Context, instruction string, project bson.ObjectID) (*Job, error) {
	instruction = strings.TrimSpace(instruction)
	if instruction == "" || utf8.RuneCountInString(instruction) > maxInstruction {
		return nil, errx.Validation("enter an instruction of 1 to 2000 characters")
	}
	tid := tenant.Get(ctx)
	who, authenticated := actor.Explicit(ctx)
	if tid == "" || !authenticated || who.KeyID() == "" {
		return nil, errx.Forbidden("a dispatch needs an authenticated caller")
	}
	id := bson.NewObjectID()
	now := utc.Now()
	job := &Job{ID: id, TenantID: tid, Owner: who.KeyID(), State: Pending, SubmittedAt: now, ExpireAt: now.Add(7 * 24 * time.Hour)}
	if _, err := j.store.InsertOne(ctx, job); err != nil {
		return nil, fmt.Errorf("create dispatch: %w", err)
	}
	in := Input{ID: id, TenantID: tid, Actor: who, Person: actor.Owner(ctx), Scope: areascope.From(ctx), Focus: areascope.Focus(ctx), Instruction: instruction, Project: project}
	if _, err := j.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "dispatch-" + id.Hex(), TaskQueue: j.queue, WorkflowExecutionTimeout: dispatchDeadline,
	}, workflowName, in); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_, removeErr := j.store.DeleteOne(cleanup, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "owner", Value: job.Owner}, {Key: "state", Value: Pending}}))
		return nil, fmt.Errorf("start dispatch: %w", errors.Join(err, removeErr))
	}
	return job, nil
}

func (j *Jobs) Status(ctx context.Context, key string) (*Job, error) {
	id, err := bson.ObjectIDFromHex(key)
	if err != nil {
		return nil, errx.NotFound("dispatch not found")
	}
	tid := tenant.Get(ctx)
	who, authenticated := actor.Explicit(ctx)
	if tid == "" || !authenticated || who.KeyID() == "" {
		return nil, errx.NotFound("dispatch not found")
	}
	var job Job
	err = j.store.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "owner", Value: who.KeyID()}})).Decode(&job)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errx.NotFound("dispatch not found")
	}
	if err != nil {
		return nil, fmt.Errorf("read dispatch: %w", err)
	}
	if job.State == Pending && !utc.Now().Before(job.SubmittedAt.Add(dispatchDeadline)) {
		job.State = Failed
		job.Result = &Result{Reply: "The dispatch expired before its result could be confirmed."}
	}
	return &job, nil
}

//nolint:gocritic // Temporal passes an activity its input by value.
func (j *Jobs) finish(ctx context.Context, in Input, state string, result Result) error {
	_, err := j.store.UpdateOne(in.context(ctx), mg.MustWithTenant(in.context(ctx), bson.D{{Key: "_id", Value: in.ID}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "state", Value: state}, {Key: "result", Value: result}}}})
	if err != nil {
		return fmt.Errorf("finish dispatch: %w", err)
	}
	return nil
}
