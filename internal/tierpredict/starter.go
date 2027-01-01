package tierpredict

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Starter starts the workflows from the hub: the prediction when a task is
// created (task.CreateHook), when it is edited right after (task.ContentHook)
// or when the owner asks again.
type Starter struct {
	tc    client.Client
	queue string
	tiers Tiers
	store Store
	log   *zap.Logger
	// whyNoRepo says why a project with repos has no repo in force; nil = not asked.
	whyNoRepo func(ctx context.Context, projectID bson.ObjectID) (string, error)
}

// NewStarter builds a Starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string, tiers Tiers, store Store, log *zap.Logger) *Starter {
	return &Starter{tc: tc, queue: queue, tiers: tiers, store: store, log: log}
}

// WithRepoReason has the Starter store why it predicts nothing for a task of a
// project that has repos but none in force.
func (s *Starter) WithRepoReason(why func(ctx context.Context, projectID bson.ObjectID) (string, error)) *Starter {
	s.whyNoRepo = why
	return s
}

// OnCreate predicts the tier of a new task, at once. A task made through MCP
// is created first and gets its scenarios and description in the calls right
// after; those edits predict again (see OnContentChanged).
func (s *Starter) OnCreate(ctx context.Context, t *taskmodel.Task) error {
	_, err := s.startRun(ctx, t, TriggerCreate, &Run{}, s.tiers.MarkCreationStarted)
	return err
}

// editWindow is how long after its creation an edit of the description or the
// scenarios still predicts again. The first calls of a task made through MCP
// fall well inside it; an edit made later never predicts, as before.
const editWindow = 3 * time.Minute

// OnContentChanged predicts again when the description or the scenarios of a
// task change shortly after its creation, so a task that was read before its
// scenarios arrived is read again with them. The newer run supersedes the
// older one by its generation. A task with the owner's own tier is skipped by
// the run itself.
func (s *Starter) OnContentChanged(ctx context.Context, t *taskmodel.Task) error {
	if t.CreatedAt.IsZero() || utc.Now().Sub(t.CreatedAt) > editWindow {
		return nil
	}
	return s.start(ctx, t, TriggerEdit)
}

// Predict starts a prediction of t, replacing any earlier one that has not
// finished. The run is stored first and synchronously, so a prediction that
// is still running is already known to be old when this one exists. If the
// workflow cannot be started the run is dropped at once, not left running.
func (s *Starter) Predict(ctx context.Context, t *taskmodel.Task) error {
	return s.start(ctx, t, TriggerPredictAgain)
}

func (s *Starter) start(ctx context.Context, t *taskmodel.Task, trigger string) error {
	_, err := s.startRun(ctx, t, trigger, &Run{}, s.tiers.MarkPredictionStarted)
	return err
}

// retry starts a prediction of input after tries failed ones, only while the task's
// newest run is still the one t was read with: a prediction that somebody else
// started meanwhile goes on. It reports whether it started one.
func (s *Starter) retry(ctx context.Context, t *taskmodel.Task, tries int, input string) (bool, error) {
	old := bson.NilObjectID.Hex() // before every run: matches only a task with none
	if t.Tier != nil && t.Tier.StartedGen != "" {
		old = t.Tier.StartedGen
	}
	return s.startRun(ctx, t, TriggerRetry, &Run{Tries: tries, Input: input}, func(ctx context.Context, t *taskmodel.Task, gen string) (bool, error) {
		return s.tiers.TakeOverPrediction(ctx, t, old, gen)
	})
}

// startRun stores run as a new one of t and starts it; claim makes it the task's newest.
func (s *Starter) startRun(ctx context.Context, t *taskmodel.Task, trigger string, run *Run,
	claim func(ctx context.Context, t *taskmodel.Task, gen string) (bool, error),
) (bool, error) {
	applies, err := s.tiers.Applies(ctx, t)
	if err != nil {
		return false, fmt.Errorf("check tier applies: %w", err)
	}
	if !applies {
		return false, s.noRepo(ctx, t)
	}
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: t.ID.Hex(), Gen: bson.NewObjectID().Hex(), Trigger: trigger}
	// First make this run the task's newest, atomically on the task: from here
	// an older run that is still applying cannot write, even before it is
	// marked superseded below.
	if marked, merr := claim(ctx, t, in.Gen); merr != nil {
		return false, fmt.Errorf("mark prediction started: %w", merr)
	} else if !marked {
		return false, nil // a newer run started meanwhile; it is the current one
	}
	run.TaskID, run.Gen, run.StartedAt = in.TaskID, in.Gen, utc.Now()
	if err = s.store.Start(ctx, run); err != nil {
		return false, err
	}
	logctx.L(ctx, s.log).Info("tier prediction: run stored", zap.String("task", t.Key), zap.String("task_id", in.TaskID), zap.String("gen", in.Gen),
		zap.String("workflow_id", "tierpredict-"+in.TaskID+"-"+in.Gen), zap.String("trigger", trigger),
		zap.Int64("since_create_ms", utc.Now().Sub(t.CreatedAt).Milliseconds()))
	_, err = s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "tierpredict-" + in.TaskID + "-" + in.Gen, TaskQueue: s.queue}, PredictWorkflow, in)
	if err != nil {
		if _, merr := s.store.Move(ctx, in.TaskID, in.Gen, []string{StateRunning}, StateDropped, bson.D{{Key: "note", Value: "the prediction could not be started"}}); merr != nil {
			logctx.L(ctx, s.log).Warn("could not close a prediction that failed to start", zap.Error(merr))
		}
		return false, fmt.Errorf("start tier prediction: %w", err)
	}
	return true, nil
}

// noRepo stores why nothing is predicted for t: a skipped run with the reason.
// A project with no repo at all has no tiers, so nothing is stored for its
// tasks. The same reason is stored once.
func (s *Starter) noRepo(ctx context.Context, t *taskmodel.Task) error {
	if s.whyNoRepo == nil {
		return nil
	}
	why, err := s.whyNoRepo(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("why the project has no repo in force: %w", err)
	}
	if why == "" {
		return nil
	}
	id := t.ID.Hex()
	last, err := s.store.Latest(ctx, id)
	if err != nil && !errors.Is(err, ErrNoRun) {
		return fmt.Errorf("read the latest run: %w", err)
	}
	if err == nil && last.State == StateSkipped && last.Note == why {
		return nil
	}
	gen := bson.NewObjectID().Hex()
	if err = s.store.Start(ctx, &Run{TaskID: id, Gen: gen, StartedAt: utc.Now()}); err != nil {
		return err
	}
	if _, err = s.store.Move(ctx, id, gen, []string{StateRunning}, StateSkipped, bson.D{{Key: "note", Value: why}}); err != nil {
		return fmt.Errorf("store why nothing is predicted: %w", err)
	}
	logctx.L(ctx, s.log).Info("tier prediction: skipped, the project has no repo in force", zap.String("task", t.Key), zap.String("task_id", id))
	return nil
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
	return r.Text(), r.State == StateRunning, nil
}

// WhyNone says why a task without a predicted tier has none, by its newest
// run; "" when there is no run.
func (s *Starter) WhyNone(ctx context.Context, taskID string) (string, error) {
	r, err := s.store.Latest(ctx, taskID)
	if errors.Is(err, ErrNoRun) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return r.WhyNone(), nil
}
