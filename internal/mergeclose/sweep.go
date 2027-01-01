package mergeclose

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/wal"
	walmodel "iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Found is an open task whose merges wait for no deploy, or that asks for a merge which
// was made.
type Found struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	Key      string `json:"key"`
	Pulls    string `json:"pulls"`
}

// Noted is a found task until its close is in the WAL, or closing it is not for iamhero any
// more. Since is when a pass first found it.
type Noted struct {
	Found
	Since time.Time
}

// MayClose reads the tasks that a merge may close.
type MayClose interface {
	// FindMayCloseAnywhere returns the tasks of all tenants in review or on hold, with
	// the pull requests that their questions ask to merge.
	FindMayCloseAnywhere(ctx context.Context) ([]*taskmodel.Task, error)
	FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
}

// SweepRecords reads the merges of tasks.
type SweepRecords interface {
	ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error)
	delivery.DeployedRepos
}

// Kept holds the found tasks between the passes.
type Kept interface {
	// Keep adds those that are not there; the others stay as they are.
	Keep(ctx context.Context, found []Found, since time.Time) error
	All(ctx context.Context) ([]Noted, error)
	Drop(ctx context.Context, taskID string) error
}

// Notes writes the WAL.
type Notes interface {
	Append(ctx context.Context, in *wal.AppendInput) (*walmodel.Entry, error)
}

// Sweep finds what the looks after a merge, an ok, a hold and a deploy left open, because
// one of them never came. The looks close, some of them hours after the pass when a hold
// ends late; what was found is kept until its close is noted.
type Sweep struct {
	Tasks   MayClose
	Records SweepRecords
	Kept    Kept
	Notes   Notes
}

// Find returns the tasks to look at, in the order of their tenants and keys, and keeps them.
func (s *Sweep) Find(ctx context.Context) ([]Found, error) {
	tasks, err := s.Tasks.FindMayCloseAnywhere(ctx)
	if err != nil {
		return nil, fmt.Errorf("find the tasks that may be closed: %w", err)
	}
	ids, byID := map[string][]bson.ObjectID{}, map[bson.ObjectID]*taskmodel.Task{}
	for _, t := range tasks {
		byID[t.ID] = t
		ids[t.TenantID] = append(ids[t.TenantID], t.ID)
	}
	var out []Found
	for tenantID, of := range ids {
		in := tenant.Set(ctx, tenantID)
		recs, err := s.Records.ByTasks(in, of)
		if err != nil {
			return nil, fmt.Errorf("read the deliveries of the tasks that may be closed: %w", err)
		}
		for i := range recs {
			rec := &recs[i]
			settled, err := delivery.Settled(in, s.Records, rec)
			if err != nil {
				return nil, fmt.Errorf("read what of %s is on production: %w", rec.TaskKey, err)
			}
			if !settled && !asksForMerged(byID[rec.TaskID], rec) {
				continue
			}
			out = append(out, Found{TenantID: tenantID, TaskID: rec.TaskID.Hex(), Key: rec.TaskKey, Pulls: pullsOf(rec)})
		}
	}
	slices.SortFunc(out, func(a, b Found) int {
		return strings.Compare(a.TenantID+" "+a.Key, b.TenantID+" "+b.Key)
	})
	if err = s.Kept.Keep(ctx, out, utc.Now().Truncate(time.Millisecond)); err != nil {
		return nil, err
	}
	return out, nil
}

func pullsOf(rec *model.Delivery) string {
	var pulls []string
	for _, p := range mergedPulls(rec) {
		pulls = append(pulls, p.String())
	}
	return strings.Join(pulls, ", ")
}

// pullsAt names the pull requests recorded as merged by at: the time of a merged one stays.
func pullsAt(rec *model.Delivery, at time.Time) string {
	then := *rec
	then.PRs = slices.DeleteFunc(slices.Clone(rec.PRs), func(p model.PR) bool { return p.At.After(at) })
	return pullsOf(&then)
}

func asksForMerged(t *taskmodel.Task, rec *model.Delivery) bool {
	return t != nil && slices.ContainsFunc(t.Questions, func(q taskmodel.Question) bool { //nolint:gocritic // a few questions
		if q.MergePR == nil || !q.WaitsForOwner() {
			return false
		}
		p := rec.FindPR(q.MergePR.Repo, q.MergePR.Number)
		return p != nil && p.State == model.PRMerged && !p.Fork
	})
}

// Note writes a WAL entry for each kept task that iamhero closed since it was found, also
// when that was after the pass that found it. The entry has the name of this one close, so
// a repeated call stores no second one. A task that fails stops no other.
func (s *Sweep) Note(ctx context.Context) error {
	kept, err := s.Kept.All(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for i := range kept {
		if err = s.note(ctx, &kept[i]); err != nil {
			failed = append(failed, fmt.Errorf("note the close of %s: %w", kept[i].Key, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Sweep) note(ctx context.Context, n *Noted) error {
	id, err := bson.ObjectIDFromHex(n.TaskID)
	if err != nil {
		return fmt.Errorf("task id: %w", err)
	}
	ctx = actor.Set(tenant.Set(ctx, n.TenantID), actor.Actor{ID: model.AutoMergeActor, Type: actor.TypeSystem, Name: model.AutoMergeActor})
	t, err := s.Tasks.FindByID(ctx, id)
	var gone *errx.Error
	if errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
		return s.Kept.Drop(ctx, n.TaskID)
	}
	if err != nil {
		return fmt.Errorf("read the task: %w", err)
	}
	at := closedSince(t, n.Since)
	switch {
	case !at.IsZero():
		// Read again for merges between the pass and the close; later ones are not named.
		recs, rerr := s.Records.ByTasks(ctx, []bson.ObjectID{id})
		if rerr != nil {
			return fmt.Errorf("read the merges of the task: %w", rerr)
		}
		pulls := n.Pulls
		if len(recs) > 0 {
			pulls = pullsAt(&recs[0], at)
		}
		if _, err = s.Notes.Append(ctx, &wal.AppendInput{
			ProjectKey: n.Key[:max(0, strings.LastIndex(n.Key, "-"))], Kind: string(walmodel.KindResult), Author: "iamhero",
			Key:   fmt.Sprintf("mergeclose-%s-%d", n.TaskID, at.UnixMilli()),
			Title: n.Key + " closed after the daily look at merged tasks",
			Body:  "- merged: " + pulls, TaskKeys: []string{n.Key},
		}); err != nil {
			return err
		}
	case t.Status == taskmodel.StatusReview || t.Status == taskmodel.StatusHold:
		return nil // it may be closed yet
	}
	return s.Kept.Drop(ctx, n.TaskID)
}

// closedSince is when iamhero last closed the task after a merge, zero when it did not
// since then.
func closedSince(t *taskmodel.Task, since time.Time) time.Time {
	var at time.Time
	for i := range t.StatusHistory {
		if c := &t.StatusHistory[i]; c.To == taskmodel.StatusDone && c.ChangedBy == model.AutoMergeActor && !c.ChangedAt.Before(since) {
			at = c.ChangedAt
		}
	}
	return at
}
