package tierdiff

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Input names the task whose hand-over to record.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	// Gen is the hand-over this read belongs to (see tasktier.Actual.Gen).
	Gen string `json:"gen"`
}

// maxCommitsPerRepo bounds the commit reads for one repo (the delivery record
// itself keeps at most 50 commits per task); more is "unavailable" rather than
// a long chain of API calls or a partial diff.
const maxCommitsPerRepo = 50

// Activity reads the task's diff and records its actual tier.
type Activity struct {
	GitHub  GitHub
	Tasks   Tasks
	Runs    Runs
	Records delivery.Storage
	Tiers   Tiers
	Log     *zap.Logger
}

// Run reads the task's diff and completes the actual tier of the hand-over.
// A GitHub failure that may pass (an error from the API, a token that could
// not be minted) is returned, so Temporal retries; a diff that cannot be read
// in full for good (no access, too many files) is recorded as unavailable.
func (a *Activity) Run(ctx context.Context, in Input) error {
	ctx, t, err := a.load(ctx, in)
	if err != nil || t == nil {
		return err
	}
	rec, err := a.Records.Find(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		rec = &model.Delivery{}
	} else if err != nil {
		return fmt.Errorf("load delivery record: %w", err)
	}
	runPRs, err := a.Runs.PRs(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("read run PRs: %w", err)
	}
	d, err := a.readDiff(ctx, in.TenantID, rec, runPRs)
	if err != nil {
		return err
	}
	return a.record(ctx, t, in.Gen, d, "read when handed over for review")
}

// RecordUnavailable is what the workflow runs once the reads have kept
// failing: the actual tier of the hand-over is unavailable, said once.
func (a *Activity) RecordUnavailable(ctx context.Context, in Input, why string) error {
	ctx, t, err := a.load(ctx, in)
	if err != nil || t == nil {
		return err
	}
	return a.record(ctx, t, in.Gen, tasktier.Diff{Unavailable: why}, "the diff could not be read")
}

// load sets the tenant and system actor on ctx and loads the task; a task
// without a tier (nil) needs nothing.
func (a *Activity) load(ctx context.Context, in Input) (context.Context, *taskmodel.Task, error) {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" || in.Gen == "" {
		return ctx, nil, temporal.NewNonRetryableApplicationError("bad tier diff input", "BadInput", err)
	}
	ctx = actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: "tier-diff", Type: actor.TypeSystem, Name: "tier-diff"})
	t, err := a.Tasks.Get(ctx, taskID)
	if err != nil {
		return ctx, nil, fmt.Errorf("load task: %w", err)
	}
	applies, err := a.Tiers.Applies(ctx, t)
	if err != nil {
		return ctx, nil, fmt.Errorf("check tier applies: %w", err)
	}
	if !applies {
		return ctx, nil, nil
	}
	return ctx, t, nil
}

func (a *Activity) record(ctx context.Context, t *taskmodel.Task, gen string, d tasktier.Diff, reason string) error {
	done, err := a.Tiers.RecordDiff(ctx, t, gen, d, reason)
	if err != nil {
		return fmt.Errorf("record actual tier: %w", err)
	}
	logctx.L(ctx, a.Log).Info("tier diff recorded", zap.String("task", t.Key), zap.Bool("written", done), zap.Int("files", len(d.Files)), zap.String("unavailable", d.Unavailable), zap.Bool("noCode", d.NoCode))
	return nil
}

// target is what to read in one repo: its PRs, or, with none, its commits.
type target struct {
	prs     []int
	commits []*model.Commit
}

// readDiff gathers the diff of every repo of the task. A part that cannot be
// read in full for good makes the whole diff unavailable: a part of a diff must
// never pass for the whole. A failure that may pass is returned as an error.
func (a *Activity) readDiff(ctx context.Context, tenantID string, rec *model.Delivery, runPRs []RunPR) (tasktier.Diff, error) {
	repos := map[string]*target{}
	get := func(repo string) *target {
		repo = strings.ToLower(repo)
		if repos[repo] == nil {
			repos[repo] = &target{}
		}
		return repos[repo]
	}
	for i := range rec.PRs {
		get(rec.PRs[i].Repo).prs = appendUnique(get(rec.PRs[i].Repo).prs, rec.PRs[i].Number)
	}
	for _, p := range runPRs {
		get(p.Repo).prs = appendUnique(get(p.Repo).prs, p.Number)
	}
	for i := range rec.Commits {
		c := &rec.Commits[i]
		get(c.Repo).commits = append(get(c.Repo).commits, c)
	}
	if len(repos) == 0 {
		return tasktier.Diff{NoCode: true}, nil
	}
	names := make([]string, 0, len(repos))
	for repo := range repos {
		names = append(names, repo)
	}
	sort.Strings(names) // a fixed order, so the same task gives the same list of shas
	var d tasktier.Diff
	for _, repo := range names {
		why, err := a.readRepo(ctx, tenantID, repo, repos[repo], rec, &d)
		if err != nil {
			return tasktier.Diff{}, err
		}
		if why != "" {
			return tasktier.Diff{Unavailable: why}, nil
		}
	}
	if len(d.SHAs) == 0 && len(d.Files) == 0 {
		return tasktier.Diff{NoCode: true}, nil // every PR was abandoned and there are no commits
	}
	return d, nil
}

func appendUnique(list []int, n int) []int {
	for _, x := range list {
		if x == n {
			return list
		}
	}
	return append(list, n)
}

// readRepo adds one repo's files and shas to d. why is set when the repo cannot
// be read in full for good; err when the failure may pass. The task's PRs and
// its linked commits are both read: a commit that no PR covers (manual work, or
// work next to an abandoned PR) must not be missed because a PR exists. One that
// is in a PR that was read is left out: the diff of the PR says what is left of
// it, and a merge of the main branch into it is not the task's work.
func (a *Activity) readRepo(ctx context.Context, tenantID, repo string, tg *target, rec *model.Delivery, d *tasktier.Diff) (why string, err error) {
	r, err := a.GitHub.Open(ctx, tenantID, repo)
	if errors.Is(err, ErrNoAccess) {
		return "repo " + repo + " of the task could not be opened (the GitHub App has no access)", nil
	}
	if err != nil {
		return "", fmt.Errorf("open %s: %w", repo, err)
	}
	for _, n := range tg.prs {
		p, err := r.Pull(ctx, n)
		if err != nil {
			return "", fmt.Errorf("read PR #%d in %s: %w", n, repo, err)
		}
		switch {
		case !p.Open && !p.Merged:
			continue // abandoned
		case !p.Full:
			return fmt.Sprintf("the changed files of PR #%d in %s could not all be listed", n, repo), nil
		}
		d.Files = append(d.Files, p.Files...)
		d.SHAs = append(d.SHAs, p.HeadSHA)
		if pr := rec.FindPR(repo, n); pr != nil {
			tg.commits = slices.DeleteFunc(tg.commits, func(c *model.Commit) bool { return rec.InPR(c, pr) })
		}
	}
	if len(tg.commits) > maxCommitsPerRepo {
		return fmt.Sprintf("the task has %d commits in %s, more than the %d read", len(tg.commits), repo, maxCommitsPerRepo), nil
	}
	seen := map[string]bool{}
	for _, linked := range tg.commits {
		sha := linked.SHA
		if seen[sha] {
			continue
		}
		seen[sha] = true
		c, err := r.Commit(ctx, sha)
		if err != nil {
			return "", fmt.Errorf("read commit %s in %s: %w", sha, repo, err)
		}
		if !c.Full {
			return fmt.Sprintf("the changed files of commit %s in %s could not all be listed", sha, repo), nil
		}
		d.Files = append(d.Files, c.Files...)
		if !slices.Contains(d.SHAs, sha) {
			d.SHAs = append(d.SHAs, sha) // every commit read is part of what the actual covers
		}
	}
	return "", nil
}
