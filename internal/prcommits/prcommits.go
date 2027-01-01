// Package prcommits records which commits a merged pull request had. A push
// event names no parents, so after a forced push the record alone cannot tell
// which of the older commits stayed on the branch; GitHub's list of the pull
// request can. It is read in the waiter, never while an event is taken.
package prcommits

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName = "prcommits.record"
	ActivityName = "prcommits.read_and_record"
)

// MaxListed is how many commits of a pull request GitHub lists.
const MaxListed = 250

// ErrNoAccess: the GitHub App may not read the repo. It is not tried again.
var ErrNoAccess = errors.New("the iamhero GitHub App cannot read this repo")

// Commit is one commit of a pull request, by full sha.
type Commit struct {
	SHA     string
	Message string
	Parents []string
}

// GitHub answers what a pull request and a commit are made of.
type GitHub interface {
	// PRCommits lists the commits of a pull request, the oldest first, at most
	// MaxListed. The list can be from before the last push.
	PRCommits(ctx context.Context, tenantID, repo string, number int) ([]Commit, error)
	// History lists sha and what is before it, the newest first, up to a limit.
	// It goes past the start of the branch. A sha always gives the same list.
	History(ctx context.Context, tenantID, repo, sha string) ([]Commit, error)
}

// Input names a merged pull request in the record of one task.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	Repo     string `json:"repo"`
	PR       int    `json:"pr"`
}

// Records are the delivery records.
type Records interface {
	delivery.Storage
	// WithPRBranch returns the project's records that have a pull request of the
	// branch, of any repo.
	WithPRBranch(ctx context.Context, projectID bson.ObjectID, branch string) ([]model.Delivery, error)
}

// Activity reads the list and writes it into the record. The list also tells which pull
// requests of other tasks came to the default branch with this one: their records get the
// commit of the merge.
type Activity struct {
	GitHub  GitHub
	Records Records
	// Looks has a task looked at whose work came to the default branch; nil = none.
	Looks delivery.MergeLooks
}

// Run is safe to repeat: a list that is recorded is not read again.
func (a *Activity) Run(ctx context.Context, in Input) error {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("bad input", "BadInput", err)
	}
	ctx = tenant.Set(ctx, in.TenantID)
	rec, err := a.Records.Find(ctx, id)
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	pr := rec.FindPR(in.Repo, in.PR)
	if pr == nil || pr.State != model.PRMerged {
		return nil
	}
	if err = a.landIn(ctx, rec, pr); err != nil {
		return err
	}
	if len(pr.Commits) == 0 {
		if err = a.list(ctx, in, rec, pr); err != nil {
			return err
		}
	}
	if rec, err = a.Records.Find(ctx, id); err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	if pr = rec.FindPR(in.Repo, in.PR); pr == nil {
		return nil
	}
	return a.bring(ctx, rec, pr, map[string]bool{})
}

// list reads the commits of pr and records them.
func (a *Activity) list(ctx context.Context, in Input, rec *model.Delivery, pr *model.PR) error {
	list, err := a.GitHub.PRCommits(ctx, in.TenantID, in.Repo, in.PR)
	if err != nil {
		return refused(fmt.Errorf("list the commits of PR #%d: %w", in.PR, err))
	}
	head := pr.HeadSHA
	shas := Under(list, head)
	if len(shas) == 0 && len(list) >= MaxListed {
		// Cut off before the head, or from before a forced push: the list cannot
		// tell which, the history of the head can.
		if list, err = a.GitHub.History(ctx, in.TenantID, in.Repo, head); err != nil {
			return refused(fmt.Errorf("read the history of the head of PR #%d: %w", in.PR, err))
		}
		shas = Under(list, head)
	}
	if len(shas) == 0 {
		return fmt.Errorf("the commits of PR #%d do not have its head yet", in.PR)
	}
	_, _, err = delivery.Change(ctx, a.Records, rec, func(d *model.Delivery) bool {
		return d.ListCommits(in.Repo, in.PR, head, shas) == nil
	})
	return err
}

// refused makes a missing access final; any other error of GitHub is tried again.
func refused(err error) error {
	if errors.Is(err, ErrNoAccess) {
		return temporal.NewNonRetryableApplicationError(err.Error(), "NoAccess", err)
	}
	return err
}

// Under returns the listed commits that head is made of. The list can be from
// before a forced push, and then has commits that are not in the merge. Empty:
// the head is not in the list, so nothing is proven.
func Under(list []Commit, head string) []string {
	at := make(map[string]*Commit, len(list))
	all := make([]string, 0, len(list))
	for i := range list {
		at[list[i].SHA] = &list[i]
		all = append(all, list[i].SHA)
	}
	if at[head] == nil {
		return nil
	}
	in := map[string]bool{}
	for next := []string{head}; len(next) > 0; {
		sha := next[len(next)-1]
		next = next[:len(next)-1]
		if at[sha] != nil && !in[sha] {
			in[sha] = true
			next = append(next, at[sha].Parents...)
		}
	}
	return slices.DeleteFunc(all, func(sha string) bool { return !in[sha] })
}

// Workflow retries for about two hours: the list may be behind the merge for
// some seconds, and GitHub's rate limit lasts up to an hour.
func Workflow(ctx workflow.Context, in Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 20, InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: 10 * time.Minute},
	})
	return workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, nil)
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Run, activity.RegisterOptions{Name: ActivityName})
}

var _ delivery.MergedCommits = (*Starter)(nil)

// Starter starts the workflow from the hub's webhook handler.
type Starter struct {
	TC    client.Client
	Queue string
}

// Read has the commits of the task's merged pull request recorded. An event
// that GitHub sends again joins the workflow that runs.
func (s *Starter) Read(ctx context.Context, taskID bson.ObjectID, repo string, number int) error {
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: taskID.Hex(), Repo: repo, PR: number}
	_, err := s.TC.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: fmt.Sprintf("prcommits-%s-%s-%d", in.TaskID, in.Repo, in.PR), TaskQueue: s.Queue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start the read of the commits of PR #%d: %w", number, err)
	}
	return nil
}
