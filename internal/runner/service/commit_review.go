package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Why a hosted Codex session does not review a commit. In each case somebody
// else can.
var (
	ErrNoCodexHost = errx.Conflict("no computer of yours that is on hosts Codex reviews (an up-to-date runner with codexSessions on): give the session_id of an open Codex session")
	ErrNoBriefs    = errx.Conflict("the runner that hosts Codex reviews is too old to pass a brief on: update it, or give the session_id of an open Codex session and send it the brief")
	ErrCodexWork   = errx.Conflict("Codex worked on this task, so another model has to review it: start it with the reviewer Claude and no session_id, then iamhero starts a Claude session for it, or give the session_id of an open one")
)

// hostSeenWithin is how long a computer may be silent and still get a review: a
// restart of its runner is no reason to ask an open session.
const hostSeenWithin = 10 * time.Minute

// maxNoVerdict is how many runs in a row may end without a verdict on a commit.
const maxNoVerdict = model.MaxNoVerdict

// CommitReviews starts hosted sessions that review one commit of a task: Codex, or
// the Claude model that is named.
// The hub uses it for start_review, the waiter for the review a tier asks for.
// All fields but Budget are required to start one.
type CommitReviews struct {
	Budget   ReviewBudget  // nil: the reviews have no limit
	Logins   *ClaudeLogins // optional: no Claude review starts at a usage limit
	Runs     runner.RunStorage
	Machines interface {
		FindActive(ctx context.Context) ([]*model.Runner, error)
	}
	Comments interface {
		FindByTaskID(ctx context.Context, taskID bson.ObjectID) ([]*taskmodel.Comment, error)
	}
	Asked  reaction.ByTask                                                                        // the automatic reviews of a task, for the round of a review
	Checks func(ctx context.Context, taskID bson.ObjectID, closed int) ([]*taskmodel.Task, error) // optional: the tasks that check a task later
	// Decide writes the comment of type decision that asks how to go on after the
	// comment back, by the actor of ctx, or returns the one that is there.
	Decide func(ctx context.Context, taskID, back bson.ObjectID, text string) (*taskmodel.Comment, error)
	// Worked tells the tasks a hosted Codex session ran on: it claims nothing.
	Worked interface {
		CodexWorked(ctx context.Context, taskIDs []bson.ObjectID) ([]bson.ObjectID, error)
	}
	// Repos are the project's confirmed repos, the default first.
	Repos     func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	Workflows runner.Workflows
	Plan      RunAllowance
	Log       *zap.Logger
	Now       func() time.Time
	Claude    func(ctx context.Context, t *taskmodel.Task, sha string) (string, error) // picks the model for ReadyClaude; optional
}

// Hosted reports whether a machine of the person in ctx can take such a run.
func (s *CommitReviews) Hosted(ctx context.Context) (bool, error) {
	rn, err := s.host(ctx, model.CodexCommits)
	return rn != nil, err
}

// host is the machine to use for what can names, nil when none can now. One that is switched off
// counts as none: the review would wait for it while an open session could read.
func (s *CommitReviews) host(ctx context.Context, can string) (*model.Runner, error) {
	rn, err := seenLast(ctx, s.Machines, model.CodexPipeline, can)
	if err != nil || rn == nil || s.Now().Sub(*rn.LastSeenAt) > hostSeenWithin {
		return nil, err
	}
	return rn, nil
}

// Ready says why no hosted session can review the commit of the task, nil when
// one can. *reaction.NotNow = only the budget of the reviews is in the way, or a
// decision that the task needs after too many backs; Ready asks for that one.
func (s *CommitReviews) Ready(ctx context.Context, t *taskmodel.Task, sha string) error {
	rn, _, err := s.machineFor(ctx, t, sha, "")
	if err != nil {
		return err
	}
	if err = s.loginFree(ctx, t, rn, ""); err != nil {
		return err
	}
	return mayReview(ctx, s.Budget, t.ProjectID)
}

// machineFor also returns the comments of the task, which it reads anyway.
func (s *CommitReviews) machineFor(ctx context.Context, t *taskmodel.Task, sha, brief string) (*model.Runner, []*taskmodel.Comment, error) {
	need := model.CodexCommits
	if sha == "" {
		need = model.ReportReviews
	}
	machine, err := s.host(ctx, need)
	if err != nil {
		return nil, nil, err
	}
	if machine == nil {
		return nil, nil, ErrNoCodexHost
	}
	if brief != "" && sha != "" {
		if machine, err = s.host(ctx, model.CodexBriefs); err != nil {
			return nil, nil, err
		}
		if machine == nil {
			return nil, nil, ErrNoBriefs
		}
	}
	worked, comments, err := s.codexWorked(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	if worked {
		return nil, nil, ErrCodexWork
	}
	if err = s.withinRounds(ctx, t, comments); err != nil {
		return nil, nil, err
	}
	return machine, comments, s.repeats(ctx, t, sha, "Codex", comments)
}

// Start queues the run, once per id: a repeat finds the run that is there.
func (s *CommitReviews) Start(ctx context.Context, in *runner.CommitReviewStart) error {
	tenantID, t := tenant.MustGet(ctx), in.Task
	have, err := s.Runs.Get(ctx, tenantID, in.RunID)
	if err == nil {
		if have.State == model.RunQueued { // a crash may have left it without its workflow
			return s.Workflows.StartRun(ctx, have)
		}
		return nil
	}
	if !errors.Is(err, runner.ErrRunNotFound) {
		return err
	}
	if err = mayReview(ctx, s.Budget, t.ProjectID); err != nil {
		return err
	}
	sha := strings.ToLower(strings.TrimSpace(in.SHA))
	noted := false
	if in.Note != nil {
		in.Brief = in.Note(ctx)
		noted = in.Brief != ""
	}
	var machine *model.Runner
	title, job := "Review of "+sha[:min(8, len(sha))]+": "+t.Title, &model.CommitReview{ReviewID: in.ReviewID, ProjectID: t.ProjectID, SHA: sha, Brief: in.Brief, Measure: in.Measure, Model: in.Model}
	data, pipeline := taskText(t), model.CodexPipeline
	if in.Model != "" {
		pipeline = model.SessionPipeline
	}
	switch {
	case in.Decision != nil:
		data += decisionText(in.Decision)
		title, job = "Decision on "+t.Title, &model.CommitReview{ReviewID: in.Decision.ID, ProjectID: t.ProjectID, Decision: in.Decision.ID}
		machine, err = s.decisionMachine(ctx, t, in.Decision)
	case !in.Reading.IsZero():
		data = t.TextToRead() // what the hash covers
		title, job = "Reading of "+t.Title, &model.CommitReview{ReviewID: in.Reading, ProjectID: t.ProjectID, Reading: in.Reading, ReadHash: t.TextHash()}
		machine, err = s.readingMachine(ctx, t, job.ReadHash)
	default:
		var comments []*taskmodel.Comment
		if in.Model != "" {
			machine, comments, err = s.claudeFor(ctx, t, sha)
		} else {
			machine, comments, err = s.machineFor(ctx, t, sha, in.Brief)
		}
		if in.Report != nil {
			if err == nil {
				err = s.silentReport(ctx, t, in.Report.ID, comments)
			}
			title, job.Report = "Report review: "+t.Title, in.Report.ID
		}
		job.Earlier, job.BackAt, job.Agreed, job.Round = earlierBack(t, comments, sha), backAt(comments), agreedDecisions(comments, t), 1
		if !in.Release && err == nil {
			job.Round, err = reaction.RoundOf(ctx, s.Asked, t.ID, comments)
		}
		data = s.freshContext(ctx, t, comments, job) + data
		if in.Report != nil {
			text := reportText(in.Report)
			job.Context, data = text+job.Context, text+data
		}
	}
	job.BriefNote = noted
	if err == nil {
		err = s.loginFree(ctx, t, machine, in.Model)
	}
	if err != nil {
		return err
	}
	// All of them: a short hash does not say which repo the commit is in.
	repos, err := s.reposOf(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	giveBack, err := s.Plan.Reserve(ctx, entitlements.QuotaAgentRuns)
	if err != nil {
		return err
	}
	now := s.Now()
	r := &model.Run{
		ID: in.RunID, TenantID: tenantID, OwnerID: caller(ctx), TaskID: t.ID, TaskKey: t.Key, Title: title, TaskData: data,
		Mode: model.ModeAuto, Pipeline: pipeline, Lane: model.CommitLane(job.ReviewID), Repos: onceEach(repos), PinnedRunnerID: &machine.ID, Scheduled: true,
		ReviewTasks: []string{t.Key}, CommitReview: job,
		State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}
	if err = s.Runs.Create(ctx, r); err != nil {
		if notStored(ctx, s.Runs, r, err) {
			giveBack(context.WithoutCancel(ctx))
		}
		return err
	}
	if err = s.Workflows.StartRun(ctx, r); err != nil {
		if eerr := endUnstarted(ctx, s.Runs, r, now, giveBack); eerr != nil {
			logctx.L(ctx, s.Log).Error("end a review run without a workflow", zap.String("run", r.ID.Hex()), zap.Error(eerr))
		}
		return fmt.Errorf("start run workflow: %w", err)
	}
	logctx.L(ctx, s.Log).Info("commit review queued", zap.String("run", r.ID.Hex()), zap.String("task", t.Key), zap.String("sha", sha))
	return nil
}
