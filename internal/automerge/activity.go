package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Input names one PR head to look at. It is only a hint from the webhook;
// the activity re-reads every fact.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	Repo     string `json:"repo"` // owner/name
	PR       int    `json:"pr"`
	SHA      string `json:"sha"`
	// LastTry: no look comes after this one, so a label that GitHub did not put on is
	// said on the task.
	LastTry bool `json:"lastTry,omitempty"`
	// LastMerge: the short looks are used up, so a merge that GitHub refuses is said on the task.
	LastMerge bool `json:"lastMerge,omitempty"`
	// Swept: the sweep asked for this look, no event of the pull request. It takes a task out
	// of review only while the ok and the lack of a hold, by which it was picked, still stand.
	Swept bool `json:"swept,omitempty"`
	// Short: a look beside another workflow of the head, which has the long waits.
	Short bool `json:"short,omitempty"`
	// ConflictOnly: a push to the default branch asked about a head without the ok.
	ConflictOnly bool `json:"conflictOnly,omitempty"`
}

// Result is what the activity did, for the workflow (it retries on wait).
type Result struct {
	Action Action `json:"action"`
	Reason string `json:"reason,omitempty"`
	// Again lists the other PRs of the task that were waiting for this one
	// and must be judged again now; the workflow runs them after this one.
	Again []Input `json:"again,omitempty"`
}

// Activity gathers the facts, asks the gate and acts. One activity does it
// all, so the conditions are checked at merge time, not earlier.
type Activity struct {
	GitHub   GitHub
	Tasks    Tasks
	Settings Settings
	Runs     Runs
	// Tiers is the tier gate; nil = tiers hold nothing.
	Tiers Tiers
	// Reviews holds a head without an ok; nil = every head is held.
	Reviews Reviews
	Records delivery.Storage
	// Reviewing is told of a head that a conflict sent back. Optional.
	Reviewing Reviewing
	// Merged has the task looked at after a merge: it may be closed now. Optional.
	Merged delivery.MergeLooks
	// Changed has the open pages of the task show what a look found. Optional.
	Changed func(ctx context.Context, taskID bson.ObjectID)
	// Said makes each comment once per (PR, head sha, outcome, reason).
	Said Said
	Log  *zap.Logger
	// CIApps are the allowed GitHub App ids for check runs;
	// empty = GitHub Actions only.
	CIApps []int64
	// Now is utc.Now; tests replace it.
	Now func() time.Time
}

// judge does the work of Run and is idempotent. The merge is guarded by the head sha (GitHub refuses a
// moved head), a record per (PR, sha) is written before the merge call, and
// a repeat sees "merged" or the same "not merged" reason already recorded:
// a redelivered webhook or a retried activity merges nothing twice and
// comments nothing twice.
func (a *Activity) judge(ctx context.Context, in Input) (Result, error) {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" || in.PR <= 0 || !reponame.Valid(in.Repo) || !gitsha.Full(in.SHA) {
		return Result{}, temporal.NewNonRetryableApplicationError("bad auto-merge input", "BadInput", err)
	}
	in.Repo = strings.ToLower(in.Repo)
	ctx = systemCtx(ctx, in.TenantID)
	t, err := a.Tasks.Get(ctx, taskID)
	if err != nil {
		return Result{}, fmt.Errorf("load task: %w", err)
	}
	if in.ConflictOnly {
		return a.conflictLook(ctx, in, t)
	}
	rec, err := a.record(ctx, t)
	if err != nil {
		return Result{}, err
	}
	f, err := a.facts(ctx, in, t, rec)
	if err != nil {
		return Result{}, err
	}
	if d := Evaluate(&f); d.Action != ActionProceed {
		return a.settle(ctx, in, t, d)
	}
	repo, err := a.GitHub.Open(ctx, in.TenantID, t.ProjectID, in.Repo)
	if errors.Is(err, ErrNoAccess) {
		return a.settle(ctx, in, t, Decision{Action: ActionBlock, Reason: err.Error()})
	}
	if err != nil {
		return Result{}, unreadable("open repo", err)
	}
	began := a.now()
	pr, err := pullRequest(ctx, repo, in.PR)
	if err != nil {
		return Result{}, unreadable("read PR", err)
	}
	// A crash after the merge call: the PR is merged and the record says that the merge
	// was ours. Finish what was started. A merge of another head is not ours.
	// One that was finished without its commit gets it here. The record is read again: the
	// merge may have been sent after it was read.
	if pr.Merged {
		if rec, err = a.record(ctx, t); err != nil {
			return Result{}, err
		}
		in = atFinish(rec, in)
	}
	if passed, yes := ours(rec, in); (yes || noCommit(rec, in)) && pr.Merged && pr.HeadSHA == in.SHA {
		return a.finishMerged(ctx, in, t, pr.MergeSHA, passed)
	}
	if rec, err = a.notMerged(ctx, in, t, rec, &pr, began); err != nil {
		return Result{}, err
	}
	in = atFinish(rec, in) // notMerged may have read the record again
	if known := rec.FindFinish(in.Repo, in.PR, in.SHA); known != nil {
		return a.finishMerged(ctx, in, t, "", known.Checks) // GitHub's answer is older than the merge
	}
	if stop, err := a.serveBuild(ctx, repo, in, t, &f, &pr); stop != nil || err != nil {
		if err != nil {
			return Result{}, err
		}
		return a.settle(ctx, in, t, *stop)
	}
	d, checks, err := a.decide(ctx, repo, in, t, rec, &f, &pr, began)
	if err != nil {
		return Result{}, err
	}
	if d.Action == ActionStartCI {
		return a.startCI(ctx, repo, in, t, &f, pr.CI, d.reviews)
	}
	if d.Action == ActionRerun {
		return a.rerun(ctx, repo, in, t, d)
	}
	a.priorityChanged(ctx, repo, in, t, &f, &pr) // after decide: the skipped run of the label is not read as a new one
	if d, err = a.toOthers(ctx, d, rec, in); err != nil {
		return Result{}, err
	}
	if d.Action == ActionMerge {
		return a.merge(ctx, repo, in, t, rec, &pr, d)
	}
	d.said = a.runSays(ctx, repo, t, &d)
	if d, err = stillFails(ctx, repo, in, t, &pr, checks, d); err != nil {
		return Result{}, err
	}
	return a.settle(ctx, in, t, d)
}

// systemCtx is ctx for the tenant, acting as the auto-merge system actor.
func systemCtx(ctx context.Context, tenantID string) context.Context {
	return actor.Set(tenant.Set(ctx, tenantID), actor.Actor{ID: model.AutoMergeActor, Type: actor.TypeSystem, Name: model.AutoMergeActor})
}

// Run judges the PR. When the verdict is final (not a wait), the other PRs of
// the task whose tier gates were waiting for it are named in Result.Again.
func (a *Activity) Run(ctx context.Context, in Input) (Result, error) {
	res, err := a.judge(ctx, in)
	if in.ConflictOnly {
		return res, err // it waits for nothing and no other pull request waits for it
	}
	uerr := a.untie(ctx, in)
	if err != nil || res.Action == ActionWait {
		a.untieLater(ctx, in, uerr)
		return res, err
	}
	if res.Action == ActionIgnore {
		a.dropWaiting(ctx, in) // closed or replaced: nothing is waiting for it any more
	}
	if err = a.lookAtMerged(ctx, in); err != nil {
		a.untieLater(ctx, in, uerr)
		return Result{}, err // the next try finds the PR merged and comes here again
	}
	if uerr != nil {
		return Result{}, uerr
	}
	res.Again = a.waitingPRs(ctx, in)
	return res, nil
}

func (a *Activity) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return utc.Now()
}

// facts collects what the hub itself knows about the PR.
func (a *Activity) facts(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery) (Facts, error) {
	enabled, err := a.Settings.Enabled(ctx, t.ProjectID)
	if err != nil {
		return Facts{}, fmt.Errorf("read setting: %w", err)
	}
	f := Facts{Enabled: enabled, Repo: in.Repo, Number: in.PR, TriggerSHA: in.SHA, TaskKey: t.Key, CIApps: a.CIApps, Now: a.now(), Reran: rerunsOf(rec, in), LastTry: in.LastTry}
	if asked := rec.CIAskOf(in.Repo, in.PR); asked != nil && asked.SHA == in.SHA {
		f.labelled = asked.Began()
	}
	if !enabled {
		return f, nil
	}
	if f.ProjectRepos, err = a.Settings.Repos(ctx, t.ProjectID); err != nil {
		return Facts{}, fmt.Errorf("read project repos: %w", err)
	}
	if f.RequiredChecks, err = a.Settings.RequiredChecks(ctx, t.ProjectID); err != nil {
		return Facts{}, fmt.Errorf("read required checks: %w", err)
	}
	if f.RunPRs, err = a.Runs.PRs(ctx, t.ID); err != nil {
		return Facts{}, fmt.Errorf("read run PRs: %w", err)
	}
	f.RunPRs = append(slices.Clone(f.RunPRs), OpenedPRs(rec)...)
	for i := range rec.Branches {
		b := &rec.Branches[i]
		if strings.EqualFold(b.Repo, in.Repo) && b.Name == taskkey.Branch(t.Key) {
			f.PushedSHA = b.LastSHA
		}
	}
	return f, nil
}
