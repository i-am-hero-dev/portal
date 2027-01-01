package reaction

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// Push is work of a task that was pushed at a time: commits on the default branch of
// a repo, or the last commit of its own open pull request PR.
type Push struct {
	Repo string    `json:"repo,omitempty"`
	SHAs []string  `json:"shas,omitempty"`
	PR   int       `json:"pr,omitempty"`
	At   time.Time `json:"at"`
}

// Pushed finds the work that answers a review which sent its task back and that
// nobody handed over. It is asked for its review like a hand-over. Without it such
// a commit stands on the shared main branch and holds the work of all others.
type Pushed struct {
	Tasks interface {
		Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	}
	Verdicts   TaskVerdicts
	Records    ByTask
	Commits    Commits
	Deliveries delivery.Storage
	GitHub     delivery.PRHeads
	Heads      delivery.LiveHeads
	// Runner is whose machines ran the task last; "" = no run of it.
	Runner func(ctx context.Context, taskID bson.ObjectID) (string, error)
	Plan   func(ctx context.Context, in PlanInput) error
	Now    func() time.Time // nil: the real time
	// Again starts the wait of newer work that took the place of a fix.
	Again func(ctx context.Context, taskID bson.ObjectID, w delivery.PushedWorkOf) error
}

// maxFixes bounds the commits that one review of pushed work names, the newest kept.
const maxFixes = 20

// Look asks for the review that is missing. Over = none is, or it is asked for now.
// Later = a review of the task goes on, or a pull request has just changed. It is
// safe to repeat: a commit has one record per kind of review.
func (p *Pushed) Look(ctx context.Context, tenantID string, taskID bson.ObjectID, pushes []Push) (Step, error) {
	over := Step{Outcome: Over}
	t, err := p.Tasks.Get(ctx, taskID)
	if err != nil {
		return over, fmt.Errorf("load task: %w", err)
	}
	said, err := p.Verdicts.Verdicts(ctx, []bson.ObjectID{taskID})
	if err != nil {
		return over, fmt.Errorf("load the verdicts: %w", err)
	}
	said, last := lastSaid(said)
	if taskmodel.IsClosed(t.Status) {
		return over, nil
	}
	rec, err := p.Deliveries.Find(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return over, nil
	}
	if err != nil {
		return over, fmt.Errorf("load the delivery record: %w", err)
	}
	// A workflow from before the wait per line sends all pushes of the task at once: none
	// keeps another from its review.
	out, failed := over, []error(nil)
	for _, line := range byLine(pushes) {
		var s Step
		var lerr error
		if line[0].PR != 0 && handedOver(t, rec, last, line) {
			s, lerr = p.inReview(ctx, tenantID, t, rec, said, line)
		} else {
			s, lerr = p.fixes(ctx, tenantID, t, rec, said, last, line)
		}
		if s.Outcome == Later {
			out = s
		}
		failed = append(failed, lerr)
	}
	return out, errors.Join(failed...)
}

// fixes asks for the review of the pushes that answer last, the back that sent the task away.
func (p *Pushed) fixes(ctx context.Context, tenantID string, t *taskmodel.Task, rec *deliverymodel.Delivery, said []*taskmodel.Comment, last *taskmodel.Comment, pushes []Push) (Step, error) {
	over, taskID := Step{Outcome: Over}, t.ID
	if last == nil || last.Review.Verdict != taskmodel.ReviewBack {
		return over, nil
	}
	// What was pushed before the back is no answer to it.
	pushes = slices.DeleteFunc(slices.Clone(pushes), func(x Push) bool { return !x.At.After(last.CreatedAt) })
	if len(pushes) == 0 {
		return over, nil
	}
	records, err := p.Records.ByTask(ctx, taskID)
	if err != nil {
		return over, fmt.Errorf("load the reviews: %w", err)
	}
	seen := reviewed{said: said, records: known(records), back: last.CreatedAt}
	in := PlanInput{TenantID: tenantID, TaskID: taskID.Hex(), Person: actor.OwnerOr(ctx, tenantID), OnlyFixes: true}
	if in.Fixes, err = p.missingOnMain(ctx, tenantID, rec, pushes, &seen); err != nil {
		return over, err
	}
	if len(records) > 0 {
		in.Person = records[0].person() // whose machines reviewed it before
	} else if person, perr := p.Runner(ctx, taskID); perr != nil {
		return over, fmt.Errorf("find whose machines worked on the task: %w", perr)
	} else if person != "" {
		in.Person = person
	}
	if slices.ContainsFunc(pushes, func(x Push) bool { return x.PR != 0 }) {
		ofTask := seen
		ofTask.records = counted(records)
		heads, wait, herr := p.missingHeads(ctx, tenantID, rec, pushes, &ofTask)
		if herr != nil {
			return over, herr
		}
		if wait != nil {
			return *wait, nil
		}
		in.Fixes = append(in.Fixes, heads...)
	}
	switch {
	case len(in.Fixes) == 0:
		return over, nil
	case t.ReviewHold.ActiveAt(utc.Now()):
		return Step{Outcome: Later, Why: "another review of the task goes on"}, nil
	}
	return over, p.Plan(ctx, in)
}

// counts leaves out the verdicts that decide nothing.
func counts(r *taskmodel.Review) bool {
	return r != nil && !r.Late && (r.Verdict != taskmodel.ReviewOK || (r.Accepts() && !r.NoSecondOpinion))
}

// reviewed is what was read of a task, or is being read.
type reviewed struct {
	said    []*taskmodel.Comment
	records []Record
	back    time.Time // when the last verdict sent the task back
}

func (v *reviewed) judged(sha string) bool {
	return slices.ContainsFunc(v.said, func(c *taskmodel.Comment) bool { return SameCommit(c.Review.SHA, sha) })
}

// asked: the commit has its review, also one that found no reviewer: once is enough.
func (v *reviewed) asked(sha string) bool {
	return v.judged(sha) || slices.ContainsFunc(v.records, func(r Record) bool { return r.names(sha) })
}

// withEarlier is in, asked for while earlier was not looked at yet: what only that
// one names is not lost. Of two fixes of one line the newer one counts, and its
// review reads the commits of both.
func (in PlanInput) withEarlier(earlier *PlanInput) PlanInput {
	if in.Head == nil || (earlier.Head != nil && earlier.Head.Quiet && !in.Head.Quiet) {
		in.Head = cmp.Or(earlier.Head, in.Head) // nobody asks again for one whose wait is over
	}
	in.OnlyFixes = in.OnlyFixes && earlier.OnlyFixes
	in.Asked = max(in.Asked, earlier.Asked)
	in.Fixes = slices.Clone(in.Fixes)
	for i := range earlier.Fixes {
		old := &earlier.Fixes[i]
		at := slices.IndexFunc(in.Fixes, func(f Fix) bool { return f.sameLine(old) })
		if at < 0 {
			in.Fixes = append(in.Fixes, *old)
			continue
		}
		if f := &in.Fixes[at]; f.PR == 0 {
			f.Commits = slices.Concat(slices.DeleteFunc(slices.Clone(old.Commits), func(c string) bool { return slices.Contains(f.Commits, c) }), f.Commits)
		}
	}
	return in
}
