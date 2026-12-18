package automerge

import (
	"context"
	"errors"
	"fmt"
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
	Tiers   Tiers
	Records delivery.Storage
	// Said makes each comment once per (PR, head sha, outcome, reason).
	Said Said
	Log  *zap.Logger
	// CIApps are the allowed GitHub App ids for check runs (HERO-343);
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
	rec, err := a.record(ctx, t)
	if err != nil {
		return Result{}, err
	}
	f, err := a.facts(ctx, in, t, rec)
	if err != nil {
		return Result{}, err
	}
	if d := Evaluate(&f); d.Action != ActionProceed {
		return a.settle(ctx, in, t, rec, d)
	}
	repo, err := a.GitHub.Open(ctx, in.TenantID, in.Repo)
	if errors.Is(err, ErrNoAccess) {
		return a.settle(ctx, in, t, rec, Decision{Action: ActionBlock, Reason: err.Error()})
	}
	if err != nil {
		return Result{}, unreadable("open repo", err)
	}
	pr, err := repo.PullRequest(ctx, in.PR)
	if err != nil {
		return Result{}, unreadable("read PR", err)
	}
	// A crash after the merge call: the PR is merged and our own "merging"
	// record says we sent it. Finish what was started.
	if e := rec.FindAutoMerge(in.Repo, in.PR, in.SHA); pr.Merged && e != nil && e.Outcome == model.AutoMergeMerging {
		return Result{Action: ActionMerge}, a.finishMerged(ctx, in, t, rec, e.Checks)
	}
	checks, total, err := repo.CheckRuns(ctx, pr.HeadSHA)
	if err != nil {
		return Result{}, unreadable("read checks", err)
	}
	d := EvaluateRemote(&f, &pr, checks, total)
	if d, err = a.tierGate(ctx, in, t, rec, &f, &pr, d); err != nil {
		return Result{}, err
	}
	if d.Action == ActionMerge {
		return a.merge(ctx, repo, in, t, rec, d)
	}
	return a.settle(ctx, in, t, rec, d)
}

// systemCtx is ctx for the tenant, acting as the auto-merge system actor.
func systemCtx(ctx context.Context, tenantID string) context.Context {
	return actor.Set(tenant.Set(ctx, tenantID), actor.Actor{ID: "auto-merge", Type: actor.TypeSystem, Name: "auto-merge"})
}

// Run judges the PR. When the verdict is final (not a wait), the other PRs of
// the task whose tier gates were waiting for it are named in Result.Again.
func (a *Activity) Run(ctx context.Context, in Input) (Result, error) {
	res, err := a.judge(ctx, in)
	if err != nil || res.Action == ActionWait {
		return res, err
	}
	if res.Action == ActionIgnore {
		a.dropWaiting(ctx, in) // closed or replaced: nothing is waiting for it any more
	}
	res.Again = a.waitingPRs(ctx, in)
	return res, nil
}

// dropWaiting removes the waiting entry of an ignored PR so it is not woken
// again. Best effort, like waitingPRs.
func (a *Activity) dropWaiting(ctx context.Context, in Input) {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil {
		return
	}
	ctx = systemCtx(ctx, in.TenantID)
	rec, err := a.Records.Find(ctx, taskID)
	if err != nil {
		return
	}
	if e := rec.FindAutoMerge(strings.ToLower(in.Repo), in.PR, in.SHA); e == nil || e.Outcome != model.AutoMergeWaiting {
		return
	}
	rec.AutoMerges = withoutEntry(rec.AutoMerges, strings.ToLower(in.Repo), in.PR, in.SHA)
	if err := a.Records.Save(ctx, rec); err != nil {
		a.Log.Warn("automerge: drop waiting entry", zap.Error(err))
	}
}

// waitingPRs finds the task's other PRs recorded as waiting for another PR.
// A failure to read is only logged: the next event for those PRs judges them
// anyway, this is the faster path.
func (a *Activity) waitingPRs(ctx context.Context, in Input) []Input {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil {
		return nil
	}
	ctx = systemCtx(ctx, in.TenantID)
	rec, err := a.Records.Find(ctx, taskID)
	if err != nil {
		if !errors.Is(err, delivery.ErrNotFound) {
			a.Log.Warn("automerge: read waiting PRs", zap.Error(err))
		}
		return nil
	}
	var out []Input
	for i := range rec.AutoMerges {
		e := &rec.AutoMerges[i]
		if e.Outcome != model.AutoMergeWaiting || (strings.EqualFold(e.Repo, in.Repo) && e.Number == in.PR) || len(out) == maxAgain {
			continue
		}
		out = append(out, Input{TenantID: in.TenantID, TaskID: in.TaskID, Repo: e.Repo, PR: e.Number, SHA: e.SHA})
	}
	return out
}

// maxAgain bounds how many waiting PRs one verdict wakes.
const maxAgain = 5

func (a *Activity) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return utc.Now()
}

// record loads the task's delivery record, or an empty one.
func (a *Activity) record(ctx context.Context, t *taskmodel.Task) (*model.Delivery, error) {
	rec, err := a.Records.Find(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		return &model.Delivery{TaskID: t.ID, TaskKey: t.Key, ProjectID: t.ProjectID}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load delivery record: %w", err)
	}
	return rec, nil
}

// facts collects what the hub itself knows about the PR.
func (a *Activity) facts(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery) (Facts, error) {
	enabled, err := a.Settings.Enabled(ctx, t.ProjectID)
	if err != nil {
		return Facts{}, fmt.Errorf("read setting: %w", err)
	}
	f := Facts{Enabled: enabled, Repo: in.Repo, Number: in.PR, TriggerSHA: in.SHA, TaskKey: t.Key, CIApps: a.CIApps}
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
	for i := range rec.Branches {
		b := &rec.Branches[i]
		if strings.EqualFold(b.Repo, in.Repo) && b.Name == "hero/"+t.Key {
			f.PushedSHA = b.LastSHA
		}
	}
	return f, nil
}
