// Package prheads keeps the last commits of a task's own open pull requests as
// GitHub has them. An event of GitHub can come late, twice or not at all, so after
// each one the pull requests are read, in the waiter, and only what was read decides
// which commit is reviewed.
package prheads

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/event"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName = "prheads.record"
	ActivityName = "prheads.read_and_record"
	// readSignal asks for a read that starts after it.
	readSignal = "read"
)

// settle is how long GitHub may still answer with the commit before a push.
const settle = 30 * time.Second

// Input names the task's own branch in one repo.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	Repo     string `json:"repo"`
	// Settled: the last event was long enough ago, so GitHub is right also where
	// the events hinted at another commit.
	Settled bool `json:"settled,omitempty"`
}

// Activity reads the pull requests, writes their heads into the record and tells of
// the new ones.
type Activity struct {
	GitHub  delivery.PRHeads
	Records delivery.Storage
	Moves   delivery.HeadMoves
	// Judge has the auto-merge look at the open pull requests of a task again: a
	// verdict or a check that came while the record was wrong was judged by what it
	// said then. Optional.
	Judge func(ctx context.Context, taskID bson.ObjectID) error
	// Unlabel takes the label that starts the checks off a pull request that has a new
	// commit. Optional.
	Unlabel func(ctx context.Context, taskID bson.ObjectID, repo string, pr int) error
	// Merged is told when the settled record has every pull request of a task merged:
	// the event of the merge may have been lost. Optional.
	Merged delivery.MergeLooks
	// Publisher is optional.
	Publisher event.Publisher
}

// Run is safe to repeat. A head is marked as told only after Moves took it, and a
// pull request as looked at only after Judge did.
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
	read := map[int]*model.HeadRead{}
	var unread error // the other pull requests are recorded all the same
	for _, p := range rec.UnmergedIn(in.Repo) {
		live, herr := a.GitHub.Head(ctx, in.TenantID, in.Repo, p.Number)
		switch {
		case errors.Is(herr, delivery.ErrNoAccess): // not tried again
			return temporal.NewNonRetryableApplicationError(herr.Error(), "NoAccess", herr)
		case herr != nil:
			unread = errors.Join(unread, fmt.Errorf("read the last commit of PR #%d: %w", p.Number, herr))
		default:
			read[p.Number] = p.ReadAs(live, in.Settled)
		}
	}
	return errors.Join(unread, a.record(ctx, rec, &in, read))
}

// record writes what was read and tells of a head that changed since the last time.
// The merge is judged again only when the reads are settled: before that GitHub may
// still be behind, and that look would be the last one.
func (a *Activity) record(ctx context.Context, rec *model.Delivery, in *Input, read map[int]*model.HeadRead) error {
	untold, unlooked, labelDue := map[int]int{}, map[int]int{}, map[int]int{}
	d, saved, err := delivery.Change(ctx, a.Records, rec, func(d *model.Delivery) bool {
		clear(untold)
		clear(unlooked)
		clear(labelDue)
		changed := false
		for _, p := range d.UnmergedIn(in.Repo) {
			r, ok := read[p.Number]
			if !ok {
				continue
			}
			switch refused := d.Confirm(p, r, utc.Now()); {
			case refused == nil:
				changed = true
			case !errors.Is(refused, model.ErrUnchanged):
				continue // it says nothing of the record as it is now
			}
			if p.State == model.PROpen && p.HeadUntold() {
				untold[p.Number] = p.HeadChanges
			}
			if a.Unlabel != nil && p.LabelDue() {
				labelDue[p.Number] = p.HeadChanges
			}
			if in.Settled && p.Unlooked() {
				unlooked[p.Number] = p.Looks
			}
		}
		if changed {
			d.UpdatedAt = utc.Now()
		}
		return changed
	})
	if err != nil {
		return err
	}
	if saved {
		a.announce(ctx, d)
	}
	if len(untold) > 0 {
		moved := slices.Sorted(maps.Keys(untold))
		if err = a.Moves.HeadMoved(ctx, rec.TaskID, in.Repo, moved); err != nil {
			return fmt.Errorf("have the new commit reviewed: %w", err)
		}
	}
	if len(unlooked) > 0 && a.Judge != nil {
		if err = a.Judge(ctx, rec.TaskID); err != nil {
			return fmt.Errorf("have the pull request judged again: %w", err)
		}
	}
	if _, all := d.AllMerged(); all && in.Settled && a.Merged != nil {
		if err = a.Merged.Look(ctx, rec.TaskID); err != nil {
			return fmt.Errorf("have the merged task looked at: %w", err)
		}
	}
	if len(untold) == 0 && len(unlooked) == 0 {
		return a.unlabel(ctx, rec, in.Repo, labelDue)
	}
	_, _, err = delivery.Change(ctx, a.Records, rec, func(d *model.Delivery) bool {
		return d.HeadsTold(in.Repo, untold, unlooked)
	})
	if err != nil {
		return err
	}
	return a.unlabel(ctx, rec, in.Repo, labelDue)
}

// Workflow reads at once, which settles the usual case, and again when no event came
// for a while. There is one per task and repo, so an older answer of GitHub never
// overwrites a newer one. The second read also makes up for a first one that failed;
// it retries for about an hour, as long as GitHub's rate limit lasts.
func Workflow(ctx workflow.Context, in Input) error {
	read := func(settled bool, tries int32) error {
		in.Settled = settled
		return workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
			StartToCloseTimeout: time.Minute,
			RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: tries, InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute},
		}), ActivityName, in).Get(ctx, nil)
	}
	asked := workflow.GetSignalChannel(ctx, readSignal)
	for {
		for asked.ReceiveAsync(nil) { //nolint:revive // the reads below cover all that came so far
		}
		if err := read(false, 2); err != nil {
			workflow.GetLogger(ctx).Warn("the pull requests are read once more", "repo", in.Repo, "error", err)
		}
		again, err := workflow.AwaitWithTimeout(ctx, settle, func() bool { return asked.Len() > 0 })
		if err != nil {
			return fmt.Errorf("wait before the second read: %w", err)
		}
		if again {
			continue
		}
		if err = read(true, 70); asked.Len() == 0 {
			return err
		}
	}
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Run, activity.RegisterOptions{Name: ActivityName})
}

var _ delivery.LiveHeads = (*Starter)(nil)

// Starter starts the workflow from the hub's webhook handler.
type Starter struct {
	TC    client.Client
	Queue string
}

// Read has the heads of the task's own pull requests in repo recorded. A workflow
// that runs reads them once more.
func (s *Starter) Read(ctx context.Context, taskID bson.ObjectID, repo string) error {
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: taskID.Hex(), Repo: repo}
	id := fmt.Sprintf("prheads-%s-%s", in.TaskID, strings.ToLower(repo))
	_, err := s.TC.SignalWithStartWorkflow(ctx, id, readSignal, nil, client.StartWorkflowOptions{ID: id, TaskQueue: s.Queue}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start the read of the pull requests in %s: %w", repo, err)
	}
	return nil
}
