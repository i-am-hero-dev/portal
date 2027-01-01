package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

var errNoStart = errx.Conflict("this server does not start such runs")

// StartOwn starts the orchestrator of the project, on a machine of the person
// who saved its settings. wake says what woke it. While one is live a second
// is refused with orchestrator.ErrRunning, which names the first.
func (s *Service) StartOwn(ctx context.Context, projectID bson.ObjectID, wake string) (*model.Run, error) {
	now := s.now()
	return s.startThrough(ctx, projectID, wake, post{}, model.NewLog(nil), now)
}

// startThrough: through is up to when wake names the events, log has the same. mail is what
// the messages among them add.
func (s *Service) startThrough(ctx context.Context, projectID bson.ObjectID, wake string, mail post, log *model.Log, through time.Time) (*model.Run, error) {
	if s.cfg.Own == nil {
		return nil, errNoStart
	}
	st, err := s.stateToStart(ctx, projectID, model.RoleOrchestrator)
	if err != nil {
		return nil, err
	}
	set := st.Settings
	// The settings were read again: what was read for one owner never goes to another's run.
	if mail.owner != "" && mail.owner != set.OwnerID {
		return nil, errOwnerChanged
	}
	goal, err := s.cfg.Tasks.GetByKey(ctx, set.Goal)
	if err != nil {
		return nil, fmt.Errorf("goal of the orchestrator: %w", err)
	}
	// A goal that is done is reached: the work goes on without it. One that was
	// cancelled says nothing about what the owner wants instead.
	if goal.ProjectID != projectID || goal.Status == taskmodel.StatusCancelled {
		return nil, errx.Conflict("the goal " + goal.Key + " is cancelled or not in this project any more: set another one in the orchestrator settings")
	}
	key := projectKey(goal.Key)
	left, err := s.cfg.Store.LastState(ctx, projectID, set.OnAt)
	if err != nil {
		return nil, err
	}
	text, err := prompt(key, s.openOf(ctx, set), st, goal, s.moves(ctx, set), left, wake)
	if err != nil {
		return nil, err
	}
	text += mail.block
	run := &model.Run{ProjectID: projectID, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, TaskKey: goal.Key, TaskID: goal.ID, Through: through, Letters: mail.letters, Log: log}
	if st.Session != nil {
		return s.startTick(ctx, st, run, text)
	}
	run.Rules = rulesID
	err = s.record(ctx, run, func() error {
		return s.cfg.Own.StartOrchestrator(actor.WithOwner(ctx, set.OwnerID), &runner.OrchestratorStart{
			ID: run.RunID, ProjectID: projectID, ProjectKey: key, Goal: goal, Slot: "orchestrator-" + projectID.Hex(), Rules: rules, Prompt: text,
		})
	})
	// Another start was faster. With the same goal the lane is taken as well.
	if errors.Is(err, runner.ErrSlotTaken) || errors.Is(err, runner.ErrRunLive) {
		if _, may := s.stateToStart(ctx, projectID, model.RoleOrchestrator); may != nil {
			return nil, may
		}
		return nil, orchestrator.ErrRunning
	}
	if err != nil {
		return nil, err
	}
	return run, nil
}

// moves is a hint: without it the run starts.
func (s *Service) moves(ctx context.Context, set *model.Settings) *orchestrator.Moves {
	now, id := s.now(), set.ProjectID.Hex()
	mv, err := s.cfg.Events.Moves(ctx, set.ProjectID, set.Sessions, now)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: the run is not told what to move", zap.String("project_id", id), zap.Error(err))
		mv = &orchestrator.Moves{Unread: true}
	}
	mv.Nobody, err = s.cfg.Events.Nobody(ctx, set.ProjectID, now)
	if mv.NobodyRead = err == nil; err == nil {
		s.markNobody(ctx, set, mv.Nobody)
	} else {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: the run is not told which tasks nobody has", zap.String("project_id", id), zap.Error(err))
	}
	mv.Held = s.heldAtLimit(ctx, set, mv)
	return mv
}

// StartExecutor starts a run that works on the task for the orchestrator of its
// project. At most Settings.Executors of them are live at once. may is asked last, right
// before the run is stored; nil asks nobody.
func (s *Service) StartExecutor(ctx context.Context, t *taskmodel.Task, may func(context.Context) error) (*model.Run, error) {
	if s.cfg.Executors == nil {
		return nil, errNoStart
	}
	st, err := s.stateToStart(ctx, t.ProjectID, model.RoleExecutor)
	if err != nil {
		return nil, err
	}
	if t.Assignment.ActiveAt(s.now()) {
		return nil, errx.Conflict(t.Key + " is handed to " + t.Assignment.Holder() + ": unassign it first")
	}
	if err = s.repeats(ctx, t); err != nil {
		return nil, err
	}
	places, err := s.places(ctx, t.ProjectID, st.Settings.Executors)
	if err != nil {
		return nil, err
	}
	run := &model.Run{ProjectID: t.ProjectID, RunID: bson.NewObjectID(), Role: model.RoleExecutor, TaskKey: t.Key, TaskID: t.ID}
	var lastLook error // no run is stored after it failed
	last := may
	if may != nil {
		last = func(ctx context.Context) error {
			lastLook = may(ctx)
			return lastLook
		}
	}
	err = s.record(ctx, run, func() error {
		for _, slot := range places { // one live run each, whoever asks at the same moment
			e := s.cfg.Executors.StartExecutor(ctx, &runner.ExecutorStart{ID: run.RunID, Task: t, Slot: slot, May: last})
			if !errors.Is(e, runner.ErrSlotTaken) {
				if e != nil && lastLook != nil {
					return notStored{e}
				}
				return e
			}
		}
		return tooMany(st.Settings.Executors)
	})
	if err != nil {
		return nil, err
	}
	return run, nil
}

// maxNoResult is how many runs in a row may end with nothing before the task
// has to change.
const maxNoResult = 2

// repeats refuses a task whose last runs ended with nothing. The owner starts
// runs another way, which does not ask.
func (s *Service) repeats(ctx context.Context, t *taskmodel.Task) error {
	n, err := s.cfg.Facts.NoResult(ctx, t.ProjectID, t.ID, maxNoResult)
	if err != nil || n < maxNoResult {
		return err
	}
	return fmt.Errorf("%w: read why on %s and settle the decision it needs with another model, or ask the owner with ask_owner for what only they can give", orchestrator.ErrNoResult, t.Key)
}

// places are the slots a new executor of the project may take: as many of the
// lowest free ones as the limit leaves room for. A live run above a lowered
// limit takes room too. Starts of the same moment see the same slots, so they
// cannot exceed the limit together.
func (s *Service) places(ctx context.Context, projectID bson.ObjectID, limit int) ([]string, error) {
	prefix := "executor-" + projectID.Hex() + "-"
	used, err := s.cfg.Facts.Slots(ctx, prefix)
	if err != nil {
		return nil, err
	}
	var free []string
	for n := 0; n < limit && len(free) < limit-len(used); n++ {
		if slot := prefix + strconv.Itoa(n); !slices.Contains(used, slot) {
			free = append(free, slot)
		}
	}
	return free, nil
}

// StopOwn stops the live session of the orchestrator. Owner only. A later event may
// start another one: Pause is what keeps it from starting.
func (s *Service) StopOwn(ctx context.Context, projectID bson.ObjectID) error {
	if _, err := owner(ctx); err != nil {
		return err
	}
	st, err := s.State(ctx, projectID)
	if err != nil {
		return err
	}
	if st.Session == nil || s.cfg.Stopper == nil {
		return errx.Conflict("no session of the orchestrator is live")
	}
	s.watch(ctx, st.Session) // it ends the run when no machine answers the stop
	if err = s.cfg.Stopper.StopOrchestrator(ctx, st.Session.RunID); err != nil {
		return err
	}
	s.changed(ctx, projectID)
	return nil
}

// notStored marks a start that ended before its run was stored, whatever the failure.
type notStored struct{ error }

func (e notStored) Unwrap() error { return e.error }

// record writes the run down before it starts, so that none is ever live
// without being counted. A run that was refused is forgotten again; after any
// other failure it may exist, and one that does not costs nothing.
func (s *Service) record(ctx context.Context, run *model.Run, start func() error) error {
	if err := s.Started(ctx, run); err != nil {
		return err
	}
	err := start()
	var refused *errx.Error
	var unstored notStored
	if err == nil || !errors.As(err, &unstored) && (!errors.As(err, &refused) || refused.Kind() == errx.KindInternal) {
		return err
	}
	if derr := s.cfg.Store.DropRun(context.WithoutCancel(ctx), run.RunID); derr != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: a run that was not started stays recorded", zap.String("run", run.RunID.Hex()), zap.Error(derr))
	}
	s.changed(ctx, run.ProjectID)
	return err
}

// projectKey is DEMO for DEMO-12.
func projectKey(taskKey string) string {
	if i := strings.LastIndexByte(taskKey, '-'); i > 0 {
		return taskKey[:i]
	}
	return taskKey
}
