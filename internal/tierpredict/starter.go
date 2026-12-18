package tierpredict

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Starter starts the workflows from the hub: the prediction when a task is
// created (task.CreateHook) or when the owner asks again, and the creation of
// subtasks when the owner accepts a split (task.AnswerHook).
type Starter struct {
	tc    client.Client
	queue string
	tiers Tiers
	store Store
	tasks Tasks // optional: lets Status finish an accepted split that never started
	log   *zap.Logger
}

// WithTasks lets the Starter read tasks, which Status needs to recover a
// split the owner accepted but whose workflow did not start.
func (s *Starter) WithTasks(t Tasks) *Starter {
	s.tasks = t
	return s
}

// NewStarter builds a Starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string, tiers Tiers, store Store, log *zap.Logger) *Starter {
	return &Starter{tc: tc, queue: queue, tiers: tiers, store: store, log: log}
}

// OnCreate predicts the tier of a new task. A task made by an accepted split
// is not predicted: it carries the tier the proposal gave it.
func (s *Starter) OnCreate(ctx context.Context, t *taskmodel.Task) error {
	if predictionSkipped(ctx) {
		return nil
	}
	return s.start(ctx, t, createDelay)
}

// createDelay holds back the prediction of a new task. A task made through
// MCP is created first and gets its tags and scenarios in the calls right
// after; a prediction that read it in between would miss the scenarios, and
// an edit never predicts again. A few seconds is far more than those calls
// take.
const createDelay = 10 * time.Second

// Predict starts a prediction of t, replacing any earlier one that has not
// finished. The run is stored first and synchronously, so a prediction that
// is still running is already known to be old when this one exists. If the
// workflow cannot be started the run is dropped at once, not left running.
func (s *Starter) Predict(ctx context.Context, t *taskmodel.Task) error {
	return s.start(ctx, t, 0)
}

func (s *Starter) start(ctx context.Context, t *taskmodel.Task, delay time.Duration) error {
	applies, err := s.tiers.Applies(ctx, t)
	if err != nil {
		return fmt.Errorf("check tier applies: %w", err)
	}
	if !applies {
		return nil
	}
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: t.ID.Hex(), Gen: bson.NewObjectID().Hex()}
	// First make this run the task's newest, atomically on the task: from here
	// an older run that is still applying cannot write, even before it is
	// marked superseded below.
	if marked, merr := s.tiers.MarkPredictionStarted(ctx, t, in.Gen); merr != nil {
		return fmt.Errorf("mark prediction started: %w", merr)
	} else if !marked {
		return nil // a newer run started meanwhile; it is the current one
	}
	if err = s.store.Start(ctx, &Run{TaskID: in.TaskID, Gen: in.Gen, StartedAt: utc.Now()}); err != nil {
		return err
	}
	_, err = s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "tierpredict-" + in.TaskID + "-" + in.Gen, TaskQueue: s.queue, StartDelay: delay}, PredictWorkflow, in)
	if err != nil {
		if _, merr := s.store.Move(ctx, in.TaskID, in.Gen, []string{StateRunning}, StateDropped, bson.D{{Key: "note", Value: "the prediction could not be started"}}); merr != nil {
			s.log.Warn("could not close a prediction that failed to start", zap.Error(merr))
		}
		return fmt.Errorf("start tier prediction: %w", err)
	}
	return nil
}

// OnAnswered acts on the owner's answer to a split question: accepting the
// recommendation starts the creation of the subtasks, any other answer
// refuses the proposal. The workflow id is the run's, so a double click or a
// repeated delivery starts nothing a second time. The answer is stored on the
// task before this runs, so when it fails (Temporal down) the answer is not
// lost: settle finishes it later, from Status.
func (s *Starter) OnAnswered(ctx context.Context, t *taskmodel.Task, q *taskmodel.Question) error {
	gen, ok := strings.CutPrefix(q.Ref, RefPrefix)
	if !ok {
		return nil
	}
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: t.ID.Hex(), Gen: gen}
	if run, err := s.store.Get(ctx, in.TaskID, gen); err == nil && run.State == StateSuperseded {
		// The owner's answer is stored already; say plainly that it did nothing.
		return errx.Validation("this proposal was replaced by a newer prediction, so nothing was created: answer the newer question")
	}
	return s.settle(ctx, in, q.AnsweredWith)
}

// settle carries out an answered proposal: accepting starts the subtask
// workflow (a closed one with the same id may start again, a running one is
// left alone), anything else refuses a proposal that still waits.
func (s *Starter) settle(ctx context.Context, in Input, answeredWith string) error {
	if answeredWith != taskmodel.AnswerRecommended {
		_, err := s.store.Move(ctx, in.TaskID, in.Gen, []string{StateProposed}, StateRefused, nil)
		return err
	}
	_, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "tiersplit-" + in.TaskID + "-" + in.Gen, TaskQueue: s.queue}, AcceptWorkflow, in)
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if err != nil && !errors.As(err, &started) {
		return fmt.Errorf("start the creation of subtasks: %w", err)
	}
	return nil
}

// recover finishes a proposal the owner already answered but that is still
// proposed or accepting: the answer is on the task, the start of the
// workflow (or the hook after an earlier answer of the same batch) failed.
// A failure is logged; the next look tries again.
func (s *Starter) recoverAnswered(ctx context.Context, r *Run) {
	if s.tasks == nil || r.QuestionID == "" || (r.State != StateProposed && r.State != StateAccepting) {
		return
	}
	t, err := s.tasks.GetByID(ctx, r.TaskID)
	if err != nil {
		s.log.Warn("could not read the task of a split proposal", zap.String("task", r.TaskID), zap.Error(err))
		return
	}
	for i := range t.Questions {
		q := &t.Questions[i]
		if q.ID != r.QuestionID || q.AnsweredAt == nil || q.Ref != RefPrefix+r.Gen {
			continue
		}
		if err = s.settle(ctx, Input{TenantID: tenant.Get(ctx), TaskID: r.TaskID, Gen: r.Gen}, q.AnsweredWith); err != nil {
			s.log.Warn("could not finish an answered split proposal", zap.String("task", r.TaskID), zap.Error(err))
		}
	}
}

// Status is the one-line state of the task's latest prediction, "" when there
// was none. It lets the task page say why a task has no predicted tier.
// busy is true while the run is still working, so the page re-reads it itself.
func (s *Starter) Status(ctx context.Context, taskID string) (text string, busy bool, err error) {
	r, err := s.store.Latest(ctx, taskID)
	if errors.Is(err, ErrNoRun) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	s.recoverAnswered(ctx, r)
	return r.Text(), r.State == StateRunning || r.State == StateAccepting, nil
}
