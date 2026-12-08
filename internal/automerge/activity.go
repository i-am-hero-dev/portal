package automerge

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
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
}

var (
	repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
	shaRe  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Activity gathers the facts, asks the gate and acts. One activity does it
// all, so the conditions are checked at merge time, not earlier.
type Activity struct {
	GitHub   GitHub
	Tasks    Tasks
	Settings Settings
	Runs     Runs
	Records  delivery.Storage
	Log      *zap.Logger
	// Now is utc.Now; tests replace it.
	Now func() time.Time
}

// Run is idempotent. The merge is guarded by the head sha (GitHub refuses a
// moved head), a record per (PR, sha) is written before the merge call, and
// a repeat sees "merged" or the same "not merged" reason already recorded:
// a redelivered webhook or a retried activity merges nothing twice and
// comments nothing twice.
func (a *Activity) Run(ctx context.Context, in Input) (Result, error) {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" || in.PR <= 0 || !repoRe.MatchString(in.Repo) || !shaRe.MatchString(in.SHA) {
		return Result{}, temporal.NewNonRetryableApplicationError("bad auto-merge input", "BadInput", err)
	}
	in.Repo = strings.ToLower(in.Repo)
	ctx = actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: "auto-merge", Type: actor.TypeSystem, Name: "auto-merge"})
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
		return Result{}, fmt.Errorf("open repo: %w", err)
	}
	pr, err := repo.PullRequest(ctx, in.PR)
	if err != nil {
		return Result{}, fmt.Errorf("read PR: %w", err)
	}
	// A crash after the merge call: the PR is merged and our own "merging"
	// record says we sent it. Finish what was started.
	if e := rec.FindAutoMerge(in.Repo, in.PR, in.SHA); pr.Merged && e != nil && e.Outcome == model.AutoMergeMerging {
		return Result{Action: ActionMerge}, a.finishMerged(ctx, in, t, rec, e.Checks)
	}
	checks, total, err := repo.CheckRuns(ctx, pr.HeadSHA)
	if err != nil {
		return Result{}, fmt.Errorf("read checks: %w", err)
	}
	d := EvaluateRemote(&f, pr, checks, total)
	if d.Action == ActionMerge {
		return a.merge(ctx, repo, in, t, rec, d)
	}
	return a.settle(ctx, in, t, rec, d)
}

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
	f := Facts{Enabled: enabled, Repo: in.Repo, Number: in.PR, TriggerSHA: in.SHA, TaskKey: t.Key}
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
