package service

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
)

var _ reaction.Epics = (*EpicReviews)(nil)

// EpicReviews starts a hosted Codex session that judges the subtasks of an epic
// when the epic is moved to review. It runs in the waiter. All fields but Budget are required.
type EpicReviews struct {
	Budget   ReviewBudget // nil: the reviews have no limit
	Runs     runner.RunStorage
	Machines interface {
		FindActive(ctx context.Context) ([]*model.Runner, error)
	}
	Tasks interface {
		FindByParentID(ctx context.Context, parentID bson.ObjectID) ([]*taskmodel.Task, error)
	}
	Comments interface {
		FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	}
	// Worked tells the tasks a hosted Codex session ran on: it claims nothing.
	Worked interface {
		CodexWorked(ctx context.Context, taskIDs []bson.ObjectID) ([]bson.ObjectID, error)
	}
	// Merged tells what the tasks' pull requests became on the default branch.
	Merged interface {
		ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]deliverymodel.Delivery, error)
	}
	// Repos are the project's confirmed repos, the default first.
	Repos     func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	Workflows runner.Workflows
	Plan      RunAllowance
	Log       *zap.Logger
	Now       func() time.Time
}

// Start queues the review of the epic's last move to review, once however often
// it is called. Nothing starts for a task without finished subtasks, or when no
// machine of the person hosts Codex reviews. At the day budget of the reviews it
// returns reaction.NotNow: the caller has to ask again.
func (s *EpicReviews) Start(ctx context.Context, t *taskmodel.Task, person string) error {
	moved := lastMoveToReview(t)
	if t.WorkStatus() != taskmodel.StatusReview || moved.IsZero() {
		return nil
	}
	ctx = actor.WithOwner(ctx, person)
	id := epicRunID(t.ID, moved)
	have, err := s.Runs.Get(ctx, t.TenantID, id)
	if err == nil {
		if have.State == model.RunQueued { // a crash may have left it without its workflow
			return s.Workflows.StartRun(ctx, have)
		}
		return nil
	}
	if !errors.Is(err, runner.ErrRunNotFound) {
		return err
	}
	machine, err := seenLast(ctx, s.Machines, model.CodexPipeline, model.CodexReviews)
	if err != nil || machine == nil {
		return err
	}
	subs, err := s.Tasks.FindByParentID(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("list the subtasks: %w", err)
	}
	b, err := s.brief(ctx, t, subs)
	if err != nil || len(b.judge) == 0 {
		return err
	}
	// All of them: a subtask does not say which repo its commits are in, and what
	// the reviewer cannot read it sends back.
	repos, err := s.Repos(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("list the project's repos: %w", err)
	}
	repos = onceEach(repos)
	if err = notLimited(ctx, s.Runs, model.Login{RunnerID: machine.ID, Codex: true}, s.Now()); err != nil {
		return err
	}
	if err = mayReview(ctx, s.Budget, t.ProjectID); err != nil {
		return err
	}
	giveBack, err := s.Plan.Reserve(ctx, entitlements.QuotaAgentRuns)
	if err != nil {
		if isRefusal(err) {
			logctx.L(ctx, s.Log).Info("no epic review: the day's allowance is used up", zap.String("task", t.Key))
			return nil
		}
		return err
	}
	now := s.Now()
	r := &model.Run{
		ID: id, TenantID: t.TenantID, OwnerID: caller(ctx), TaskID: t.ID, TaskKey: t.Key, Title: t.Title, TaskData: b.text(t),
		Mode: model.ModeAuto, Pipeline: model.CodexPipeline, Lane: model.EpicLane, Repos: repos, ReviewTasks: b.judge, ReviewOf: t.ProjectID, PinnedRunnerID: &machine.ID,
		Scheduled: true, State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}
	if err = s.Runs.Create(ctx, r); err != nil {
		giveBack(context.WithoutCancel(ctx))
		if errors.Is(err, runner.ErrRunLive) {
			return fmt.Errorf("the epic's review from before still runs: %w", err)
		}
		return err
	}
	logctx.L(ctx, s.Log).Info("epic review queued", zap.String("run", id.Hex()), zap.String("task", t.Key), zap.Int("subtasks", len(b.judge)))
	return s.Workflows.StartRun(ctx, r)
}

// onceEach keeps the order. Repos of two hosts can have the same owner/name.
func onceEach(repos []string) []string {
	var out []string
	for _, repo := range repos {
		if !slices.Contains(out, repo) {
			out = append(out, repo)
		}
	}
	return out
}

// epicBrief sorts the subtasks: which the reviewer judges, and why not the others.
type epicBrief struct {
	judge []string // keys
	lines []string
	other []string
}

func (s *EpicReviews) brief(ctx context.Context, t *taskmodel.Task, subs []*taskmodel.Task) (*epicBrief, error) {
	b := &epicBrief{}
	ids := make([]bson.ObjectID, len(subs))
	for i, sub := range subs {
		ids[i] = sub.ID
	}
	byCodex, err := s.Worked.CodexWorked(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load the runs of the subtasks: %w", err)
	}
	merged, err := s.mergedAs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, sub := range subs {
		line := "- " + sub.Key + " (" + sub.Status + ") " + sub.Title
		if sub.WorkStatus() != taskmodel.StatusReview && sub.Status != taskmodel.StatusDone {
			b.other = append(b.other, line+": not handed over")
			continue
		}
		comments, err := s.Comments.FindByTaskID(ctx, sub.ID)
		if err != nil {
			return nil, fmt.Errorf("load the comments of %s: %w", sub.Key, err)
		}
		if slices.Contains(byCodex, sub.ID) || taskmodel.WorkedByCodex(sub, comments) {
			b.other = append(b.other, line+": Codex worked on it, another model has to review it")
			continue
		}
		b.judge, b.lines = append(b.judge, sub.Key), append(b.lines, line+merged[sub.ID])
	}
	if len(b.judge) == 0 && len(b.other) > 0 {
		logctx.L(ctx, s.Log).Info("no epic review: Codex may judge none of the subtasks", zap.String("task", t.Key))
	}
	return b, nil
}

// mergedAs says for each task under which commits its pull requests are on the
// default branch: after a squash merge its own commits are not there.
func (s *EpicReviews) mergedAs(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]string, error) {
	recs, err := s.Merged.ByTasks(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load the pull requests of the subtasks: %w", err)
	}
	out := map[bson.ObjectID]string{}
	for i := range recs {
		for j := range recs[i].PRs {
			p := &recs[i].PRs[j]
			if p.State == deliverymodel.PRMerged && p.Base == "" && p.MergeSHA != "" {
				out[recs[i].TaskID] += fmt.Sprintf("; merged as %s in %s (pull request #%d)", p.MergeSHA, p.Repo, p.Number)
			}
		}
	}
	return out, nil
}

// text is the task data of the first message.
func (b *epicBrief) text(t *taskmodel.Task) string {
	out := "Subtasks to judge:\n" + strings.Join(b.lines, "\n")
	if len(b.other) > 0 {
		out += "\n\nSubtasks you do not judge:\n" + strings.Join(b.other, "\n")
	}
	return out + "\n\nThe epic:\n" + taskText(t)
}

func lastMoveToReview(t *taskmodel.Task) time.Time {
	for i := len(t.StatusHistory) - 1; i >= 0; i-- {
		if t.StatusHistory[i].To == taskmodel.StatusReview {
			return t.StatusHistory[i].ChangedAt
		}
	}
	return time.Time{}
}

// epicRunID is the same for every start of one move to review, so a repeated
// start finds its run. It begins with the time of the move, as every id does.
func epicRunID(task bson.ObjectID, moved time.Time) bson.ObjectID {
	sum := sha256.Sum256(fmt.Appendf(nil, "epic-review %s %d", task.Hex(), moved.UnixMilli()))
	var id bson.ObjectID
	binary.BigEndian.PutUint32(id[:4], uint32(moved.Unix())) //nolint:gosec // as in every ObjectID
	copy(id[4:], sum[:])
	return id
}
