package filing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// effectLimit is how long one effect of a reopen may take: a stalled one then holds neither
// the effects after it nor the rest of the filing run.
const effectLimit = 5 * time.Second

// moveMayCome is far more than the attempts of one filing run live.
const moveMayCome = time.Hour

// deliverOwed does the effects of the round's reopens side by side, so stalls do not add up, and
// returns the keys it tried. It leaves out those in tried, and on the first pass of a step (tried
// nil) the pending records, which are due only once filed: else they would stay marked as owing.
func (f *Filer) deliverOwed(ctx context.Context, r *model.Round, tried map[string]bool) map[string]bool {
	now := map[string]bool{}
	var wg sync.WaitGroup
	for _, rec := range r.Filings {
		if !rec.Owed || rec.TaskID == nil || tried[rec.Key] || tried == nil && rec.State == model.FilingPending {
			continue
		}
		now[rec.Key] = true
		wg.Go(func() {
			if err := f.deliver(ctx, r, rec); err != nil {
				logctx.L(ctx, f.log()).Warn("epic QA: a reopen is not complete, tried again", zap.String("round", r.ID.Hex()), zap.String("finding", rec.Key), zap.Error(err))
			}
		})
	}
	wg.Wait()
	return now
}

// deliver does each effect that is not done; one that fails does not hold the others.
func (f *Filer) deliver(ctx context.Context, r *model.Round, rec model.Filing) error {
	look, done := context.WithTimeout(ctx, f.limit())
	t, err := f.Tasks.FindByIDWithDeleted(look, *rec.TaskID)
	done()
	if errors.Is(err, task.ErrTaskNotFound) { // nobody to say it to, ever
		return f.delivered(ctx, r.ID, rec.Key)
	}
	if err != nil {
		return fmt.Errorf("read the reopened task: %w", err)
	}
	if t.QAReopenedBy(r.ID) == nil {
		// The move may still come: from a slow attempt, also after the record was cancelled.
		if rec.State == model.FilingPending || rec.At != nil && f.Now().Sub(*rec.At) < moveMayCome {
			return nil
		}
		return f.delivered(ctx, r.ID, rec.Key)
	}
	var errs []error
	for _, e := range []struct {
		name string
		do   func(context.Context, *model.Round, *taskmodel.Task, string) error
	}{
		{model.EffectParent, f.revertParent},
		{model.EffectComment, f.comment},
		{model.EffectAudit, f.audit},
		{model.EffectEvent, f.publish},
		{model.EffectNotice, f.notice},
	} {
		if slices.Contains(rec.Sent, e.name) {
			continue
		}
		err := f.within(ctx, func(one context.Context) error { return e.do(one, r, t, rec.Key) })
		if err != nil {
			errs = append(errs, fmt.Errorf("%s of %s: %w", e.name, t.Key, err))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return f.delivered(ctx, r.ID, rec.Key)
}

// within stops waiting for an effect at its limit, also for one that does not listen: the
// publisher goes on sending after its caller gave up. The call ends by itself later.
func (f *Filer) within(ctx context.Context, do func(context.Context) error) error {
	one, done := context.WithTimeout(ctx, f.limit())
	defer done()
	ended := make(chan error, 1)
	go func() { ended <- do(one) }()
	select {
	case err := <-ended:
		return err
	case <-one.Done():
		return one.Err()
	}
}

// delivered ends what a record owes, within the limit of an effect: a write that stalls
// leaves the record owed and does not hold the step.
func (f *Filer) delivered(ctx context.Context, roundID bson.ObjectID, key string) error {
	one, done := context.WithTimeout(ctx, f.limit())
	defer done()
	return f.Rounds.Delivered(one, roundID, key)
}

// limit is how long one effect, or one look for a destination, may take.
func (f *Filer) limit() time.Duration { return cmp.Or(f.EffectLimit, effectLimit) }

// ack records an effect that was done.
func (f *Filer) ack(ctx context.Context, r *model.Round, key, effect string) error {
	_, err := f.Rounds.Ack(ctx, r.ID, key, effect)
	return err
}

// revertParent can be repeated: a parent that a person closed after the reopen stays closed.
func (f *Filer) revertParent(ctx context.Context, r *model.Round, t *taskmodel.Task, key string) error {
	if t.DeletedAt == nil && t.ParentTaskID != nil && !taskmodel.IsClosed(t.Status) && !taskmodel.IsParked(t.Status) {
		if err := f.Tasks.ReopenDoneParent(ctx, t); err != nil {
			return err
		}
	}
	return f.ack(ctx, r, key, model.EffectParent)
}

func (f *Filer) comment(ctx context.Context, r *model.Round, t *taskmodel.Task, key string) error {
	if fd := r.Finding(key); fd != nil && t.DeletedAt == nil {
		body := fmt.Sprintf("QA round %d of %s: still open.\n\n**Evidence**\n\n%s", r.Number, r.EpicKey, fd.Evidence)
		_, err := f.Comments.CreateWithID(ctx, commentID(r.ID, key), t.ID.Hex(), cut(body, taskmodel.MaxCommentBodyLength), taskmodel.CommentNote)
		if err != nil && !errors.Is(err, task.ErrCommentExists) && !errors.Is(err, task.ErrTaskNotFound) {
			return err
		}
	}
	return f.ack(ctx, r, key, model.EffectComment)
}

// audit is claimed before it is written: never twice. A deleted task keeps its row.
func (f *Filer) audit(ctx context.Context, r *model.Round, t *taskmodel.Task, key string) error {
	mine, err := f.Rounds.Ack(ctx, r.ID, key, model.EffectAudit)
	if mine {
		f.Tasks.AuditQAReopen(ctx, t)
	}
	return err
}

// publish is acknowledged after it was sent: a page that hears it twice only reads again.
func (f *Filer) publish(ctx context.Context, r *model.Round, t *taskmodel.Task, key string) error {
	if t.DeletedAt == nil {
		if err := f.Tasks.PublishQAReopen(ctx, t); err != nil {
			return err
		}
	}
	return f.ack(ctx, r, key, model.EffectEvent)
}

// notice is claimed before it is sent: never twice. It is sent only while the task is as
// this move left it, so a holder never hears of an old move. The task is read before the
// claim: a failed read leaves the notice owed.
func (f *Filer) notice(ctx context.Context, r *model.Round, t *taskmodel.Task, key string) error {
	now, err := f.Tasks.FindByIDWithDeleted(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("read the task for the notice: %w", err)
	}
	mine, err := f.Rounds.Ack(ctx, r.ID, key, model.EffectNotice)
	if err != nil || !mine {
		return err
	}
	if m := now.QAReopenedBy(r.ID); m != nil && now.DeletedAt == nil && now.WorkStatus() == taskmodel.StatusTodo && now.Round() == m.Moves+1 {
		f.Tasks.NotifyQAReopen(ctx, now)
	}
	return nil
}
