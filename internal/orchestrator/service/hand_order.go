package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
)

// pullsPerSession is how many open pull requests a session for tasks allows before no new
// task starts.
const pullsPerSession = 2

// compareWork orders two tasks: the step, then the priority, then the older one.
func compareWork(a, b orchestrator.Step, x, y *taskmodel.Task) int {
	all := taskmodel.AllPriorities()
	rank := func(p string) int {
		if i := slices.Index(all, p); i >= 0 {
			return i
		}
		return slices.Index(all, taskmodel.PriorityMedium)
	}
	return cmp.Or(cmp.Compare(a, b), cmp.Compare(rank(y.Priority), rank(x.Priority)), x.CreatedAt.Compare(y.CreatedAt), strings.Compare(x.Key, y.Key))
}

// workStep is the step of a task to hand out as work, from the step that is stored of it.
func workStep(stored orchestrator.Step) orchestrator.Step {
	if stored == orchestrator.StepApproved || stored == orchestrator.StepOpenPR || stored == orchestrator.StepText {
		return stored
	}
	return orchestrator.StepStart
}

// orderBacks sorts the backs: those with an open pull request first. When the steps cannot be
// read they are ordered without them.
func (s *Service) orderBacks(ctx context.Context, backs []orchestrator.UnheldBack) error {
	of := make([]*taskmodel.Task, len(backs))
	for i := range backs {
		of[i] = backs[i].Task
	}
	stored, err := s.cfg.Events.Steps(ctx, of)
	step := func(u *orchestrator.UnheldBack) orchestrator.Step {
		if at := stored[u.Task.ID]; at == orchestrator.StepApproved || at == orchestrator.StepOpenPR {
			return orchestrator.StepOpenPR
		}
		return orchestrator.StepBack
	}
	slices.SortStableFunc(backs, func(a, b orchestrator.UnheldBack) int { //nolint:gocritic // sorted by value
		return compareWork(step(&a), step(&b), a.Task, b.Task)
	})
	return err
}

// candidates is one reading of the work to hand out, shared by the passes of a look.
type candidates struct {
	scan  scan
	read  bool
	tasks []taskmodel.Task
	steps map[bson.ObjectID]orchestrator.Step
}

// scan is what can be started, read once per look.
type scan struct {
	done  bool
	tasks []taskmodel.Task
}

// scanned returns a copy that the caller may cut.
func (s *Service) scanned(ctx context.Context, projectID bson.ObjectID, now time.Time, c *scan) ([]taskmodel.Task, error) {
	if !c.done {
		tasks, err := s.cfg.Events.Startable(ctx, projectID, now)
		if err != nil {
			return nil, err
		}
		c.done, c.tasks = true, tasks
	}
	return slices.Clone(c.tasks), nil
}

// read fills c once and returns a copy that the caller may cut.
func (s *Service) read(ctx context.Context, set *model.Settings, now time.Time, critical bool, c *candidates) ([]taskmodel.Task, map[bson.ObjectID]orchestrator.Step, error) {
	if !c.read {
		tasks, steps, err := s.work(ctx, set, now, critical, c)
		if err != nil {
			return nil, nil, err
		}
		c.read, c.tasks, c.steps = true, tasks, steps
	}
	return slices.Clone(c.tasks), c.steps, nil
}

// handApproved gives out the approved work that nobody holds. It goes before the backs, so
// it runs before handBacks takes the free sessions.
func (s *Service) handApproved(ctx context.Context, set *model.Settings, now time.Time, look bson.ObjectID, critical bool, c *candidates) (again time.Time) {
	if s.cfg.HandOuts == nil || set.HandOut == model.HandOutOff {
		return again
	}
	budget := cmp.Or(s.cfg.HandBudget, handBudget)
	ctx, cancel := context.WithTimeout(actor.WithOwner(ctx, set.OwnerID), budget)
	defer cancel()
	if n, err := s.cfg.Events.OpenPulls(ctx, set.ProjectID); err == nil && n == 0 {
		return again // nothing is approved without an open pull request
	}
	// Uncounted, the approved work still goes first.
	failed := func(err error) time.Time {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: approved work not handed out", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
		return now.Add(handRetry)
	}
	free, err := s.freeSessions(ctx, set, now)
	if err != nil {
		return failed(err)
	}
	if len(free) == 0 {
		return again
	}
	tasks, steps, err := s.read(ctx, set, now, critical, c)
	if err != nil {
		return failed(err)
	}
	approved := func(t taskmodel.Task) bool { return steps[t.ID] == orchestrator.StepApproved } //nolint:gocritic // the signature of DeleteFunc
	c.tasks = slices.DeleteFunc(c.tasks, approved)                                              // the second pass does not try them again
	tasks = slices.DeleteFunc(tasks, func(t taskmodel.Task) bool { return !approved(t) })       //nolint:gocritic // a few
	log := func(what string, err error) time.Time { return failed(fmt.Errorf("%s: %w", what, err)) }
	tasks, again = s.notPending(ctx, tasks, now, log)
	return sooner(again, s.giveEach(ctx, set, now, look, tasks, free))
}

// withinLimit leaves out the tasks to start that are not critical while the open pull
// requests are at the limit, or when they cannot be counted. held: it left some out.
func (s *Service) withinLimit(ctx context.Context, set *model.Settings, tasks []taskmodel.Task, steps map[bson.ObjectID]orchestrator.Step) ([]taskmodel.Task, bool, error) {
	starts := func(t taskmodel.Task) bool { //nolint:gocritic // the signature of DeleteFunc
		return steps[t.ID] == orchestrator.StepStart && t.Priority != taskmodel.PriorityCritical
	}
	if !slices.ContainsFunc(tasks, starts) {
		return tasks, false, nil
	}
	n, err := s.cfg.Events.OpenPulls(ctx, set.ProjectID)
	if err == nil && n < pullLimit(set) {
		return tasks, false, nil
	}
	if err != nil {
		err = fmt.Errorf("count the open pull requests: %w", err)
	}
	return slices.DeleteFunc(tasks, starts), true, err
}

// heldAtLimit says why no new task may start, "" when one may or the run has none before it:
// no task to start in the list, none to move, and the list was read.
func (s *Service) heldAtLimit(ctx context.Context, set *model.Settings, mv *orchestrator.Moves) string {
	starts := func(t orchestrator.Unassigned) bool {
		return t.Step == orchestrator.StepStart && t.Priority != taskmodel.PriorityCritical
	}
	if mv.NobodyRead && !mv.Unread && len(mv.Tasks) == 0 && !slices.ContainsFunc(mv.Nobody, starts) {
		return ""
	}
	n, err := s.cfg.Events.OpenPulls(ctx, set.ProjectID)
	switch {
	case err != nil:
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: open pull requests not counted", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
		return "open pull requests not counted"
	case n >= pullLimit(set):
		return "at the limit of open pull requests: " + strconv.Itoa(n)
	}
	return ""
}
