// Package temporal runs the security scans in the waiter: one workflow per project,
// started by a sweep when its interval is over.
package temporal

import (
	"errors"
	"time"

	"go.temporal.io/sdk/activity"
	sdktemporal "go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName      = "secscan.project"
	SweepWorkflowName = "secscan.sweep"
	beginActivity     = "secscan.begin"
	pinActivity       = "secscan.pin"
	listActivity      = "secscan.list"
	readActivity      = "secscan.read"
	lastingActivity   = "secscan.lasting"
	moveActivity      = "secscan.move"
	finishActivity    = "secscan.finish"
	startDueActivity  = "secscan.start_due"
	fileTasksActivity = "secscan.file_tasks"
	// fileTasksVersion: the sweep also makes the tasks of the findings that wait.
	fileTasksVersion = "file-tasks"
	holdActivity     = "secscan.hold_findings"
	// holdVersion: the sweep also holds the commits of the findings that must not ship.
	holdVersion = "hold-findings"
	// holdTime is for a full pass whose every look runs into its own limit.
	holdTime = 150 * time.Second

	// batch is how many commits one step reads: a step that is repeated reads these again.
	batch = 25
	// lastingVersion: after a problem of a commit the branch is asked whether the pinned
	// head is still in it. Older scans offer to go on without that.
	lastingVersion = "ask-the-branch-after-a-read-problem"
	// attempts of a step. The last one gives up on a commit that GitHub does not give.
	attempts = 7
	// keyError is the type of the error of a read whose key for the path ids does not open.
	keyError = "PathKey"
)

// WorkflowID is one id per project, so a project never has two scans at once.
func WorkflowID(projectID string) string { return "secscan-" + projectID }

// Workflow scans the repos of a project one after the other. What it reads is fixed by
// the pin and list steps and stays in the workflow, so a repeated step reads the same commits.
// One repo that cannot be read does not stop the others.
func Workflow(ctx workflow.Context, in secscan.Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 3, MaximumInterval: 10 * time.Minute, MaximumAttempts: attempts},
	})
	var plan secscan.Plan
	if err := workflow.ExecuteActivity(ctx, beginActivity, in).Get(ctx, &plan); err != nil || plan.Over {
		return err
	}
	s := &scan{until: workflow.Now(ctx).Add(readTime), in: in}
	res := model.Result{StartedAt: plan.At, Repos: len(plan.Repos), Offs: plan.Offs}
	// All of them before the first one is read, or a push meanwhile would be in this scan.
	pinned, errs := make([]secscan.Range, len(plan.Repos)), make([]error, len(plan.Repos))
	for i, repo := range plan.Repos {
		errs[i] = s.step(ctx, pinActivity, repo, &pinned[i])
	}
	for i, repo := range plan.Repos {
		var p *model.Problem
		err := errs[i]
		if err == nil {
			p, err = s.repo(ctx, repo, &pinned[i], &res)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil { // its text may hold an answer of GitHub, so it stays in the log
			workflow.GetLogger(ctx).Warn("repo not scanned", "repo", repo, "error", err)
			p = &model.Problem{Repo: repo, Why: "reading it from GitHub failed; the next scan tries again"}
			if app := (*sdktemporal.ApplicationError)(nil); errors.As(err, &app) && app.Type() == keyError {
				p.Why = "iamhero cannot open the key for its file names: the encryption key of the server was changed without the old one"
			} else if !workflow.Now(ctx).Before(s.until) {
				p.Why = "there was no time left to read it; the next scan tries again"
			}
		}
		if p != nil {
			res.Problems = append(res.Problems, *p)
		}
	}
	// A waiter from before this does not know the steps, and may have run this scan so far.
	if plan.Models && workflow.GetVersion(ctx, modelVersion, workflow.DefaultVersion, 1) >= 1 {
		if res.Read = s.read(ctx, &plan, pinned, errs); ctx.Err() != nil {
			return ctx.Err()
		}
	}
	err := workflow.ExecuteActivity(ctx, finishActivity, in, res).Get(ctx, nil)
	if err != nil && ctx.Err() == nil { // nobody makes up for it later
		workflow.GetLogger(ctx).Error("the end of a security scan was not stored or not reported", "project_id", in.ProjectID, "error", err)
	}
	return err
}

// scan is the reading of the repos, which has to end at a time.
type scan struct {
	until time.Time
	in    secscan.Input
}

func (s *scan) step(ctx workflow.Context, name string, arg, out any) error {
	left := s.until.Sub(workflow.Now(ctx))
	if left <= 0 {
		return errors.New("no time left")
	}
	return workflow.ExecuteActivity(workflow.WithScheduleToCloseTimeout(ctx, left), name, s.in, arg).Get(ctx, out)
}

// repo returns a problem when the repo was not read in full. Its checkpoint stays then.
func (s *scan) repo(ctx workflow.Context, repo string, pinned *secscan.Range, res *model.Result) (*model.Problem, error) {
	r := *pinned
	if r.Problem == "" {
		r = secscan.Range{}
		if err := s.step(ctx, listActivity, *pinned, &r); err != nil {
			return nil, err
		}
	}
	if r.Problem != "" {
		return problemOf(&r), nil
	}
	problem := ""
	for at := 0; at < len(r.SHAs); at += batch {
		var out secscan.BatchResult
		b := secscan.Batch{Repo: repo, SHAs: r.SHAs[at:min(at+batch, len(r.SHAs))]}
		if err := s.step(ctx, readActivity, b, &out); err != nil {
			return nil, err
		}
		res.Commits += len(b.SHAs) - out.Skipped
		res.Found += out.Found
		if problem == "" {
			problem = out.Problem
		}
	}
	if problem != "" {
		if workflow.GetVersion(ctx, lastingVersion, workflow.DefaultVersion, 1) < 1 {
			r.Problem, r.Lasting = problem, true
			return problemOf(&r), nil
		}
		var asked secscan.Range
		r.SHAs, r.Problem = nil, problem
		if err := s.step(ctx, lastingActivity, r, &asked); err != nil {
			workflow.GetLogger(ctx).Warn("not known whether the head is in the branch", "repo", repo, "error", err)
			return problemOf(&r), nil // without a way to go on
		}
		return problemOf(&asked), nil
	}
	r.SHAs, r.Offs = nil, res.Offs
	return nil, s.step(ctx, moveActivity, r, nil)
}

func problemOf(r *secscan.Range) *model.Problem {
	p := &model.Problem{Repo: r.Repo, Why: r.Problem}
	if r.Lasting {
		p.From, p.Head = r.From, r.Head
	}
	return p
}

// Sweep starts the scans that are due.
func Sweep(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 1}, // the next sweep tries again
	})
	due := workflow.ExecuteActivity(ctx, startDueActivity).Get(ctx, nil)
	// Apart from the due scans: a finding of a scan that is off, not due or moved on
	// still gets its task. A failure is retried by a later sweep.
	if workflow.GetVersion(ctx, fileTasksVersion, workflow.DefaultVersion, 1) < 1 {
		return due
	}
	filed := workflow.ExecuteActivity(ctx, fileTasksActivity).Get(ctx, nil)
	if workflow.GetVersion(ctx, holdVersion, workflow.DefaultVersion, 1) < 1 {
		return errors.Join(due, filed)
	}
	slow := workflow.WithStartToCloseTimeout(ctx, holdTime)
	return errors.Join(due, filed, workflow.ExecuteActivity(slow, holdActivity).Get(slow, nil))
}

// Register registers the workflows and activities on the waiter's worker.
func Register(w worker.Registry, a *Activities) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterWorkflowWithOptions(Sweep, workflow.RegisterOptions{Name: SweepWorkflowName})
	for name, f := range map[string]any{
		beginActivity: a.Begin, pinActivity: a.Pin, listActivity: a.List, readActivity: a.Read, lastingActivity: a.Lasting,
		moveActivity: a.Move, finishActivity: a.Finish, startDueActivity: a.StartDue, fileTasksActivity: a.FileTasks,
		holdActivity:     a.HoldFindings,
		readListActivity: a.ReadList, readCommitActivity: a.ReadCommit, readMoveActivity: a.ReadMove,
	} {
		w.RegisterActivityWithOptions(f, activity.RegisterOptions{Name: name})
	}
}
