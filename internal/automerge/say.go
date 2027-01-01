package automerge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// sayOnce records the entry and comments once per (PR, head sha, outcome,
// reason). The entry is written first and holds the head until the task is told,
// so no merge starts between the verdict and what is said and done about it; false
// means that another look was faster and nothing was done. act does what belongs
// to the verdict and returns the comment. The hold of a look that died ends by
// itself.
func (a *Activity) sayOnce(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge, act func() (string, error)) (bool, error) {
	return a.sayOnceBy(ctx, t, entry, a.Tasks.Comment, act)
}

// say writes a comment on a task.
type say func(ctx context.Context, id bson.ObjectID, body string) error

func (a *Activity) sayOnceBy(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge, by say, act func() (string, error)) (bool, error) {
	return a.sayWhen(ctx, t, entry, func(rec *model.Delivery) error { return rec.Settle(entry) }, by, act)
}

// sayWhen is sayOnceBy with a write of its own: settle gets the record that is saved, once
// more for each try, and refuses by an error. act answers errOvertaken when the verdict does
// not stand any more: then nothing is said, and the one from before is back.
func (a *Activity) sayWhen(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge, settle func(*model.Delivery) error, by say, act func() (string, error)) (bool, error) {
	entry.Telling = bson.NewObjectID()
	var before *model.AutoMerge
	if _, took, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		before = rec.CopyAutoMerge(entry.Repo, entry.Number, entry.SHA)
		return settle(rec) == nil
	}); err != nil || !took {
		return false, err
	}
	said := false
	defer func() {
		if said {
			a.told(context.WithoutCancel(ctx), t, entry)
			return
		}
		a.letGo(context.WithoutCancel(ctx), t, entry.Number, func(rec *model.Delivery) error { return rec.NotTold(entry) })
	}()
	body, err := act()
	if errors.Is(err, errOvertaken) {
		a.letGo(context.WithoutCancel(ctx), t, entry.Number, func(rec *model.Delivery) error { return rec.Unsettle(entry, before) })
	}
	if err != nil {
		return true, err
	}
	err = a.commentBy(ctx, t, sayKey(entry), body, by)
	said = err == nil
	return true, err
}

// told lets the head go. A failure is only logged: a merge then waits until the
// hold is too old.
func (a *Activity) told(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge) {
	a.letGo(ctx, t, entry.Number, func(rec *model.Delivery) error { return rec.Told(entry) })
}

// letGo ends a hold by end.
func (a *Activity) letGo(ctx context.Context, t *taskmodel.Task, number int, end func(*model.Delivery) error) {
	if _, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool { return end(rec) == nil }); err != nil {
		logctx.L(ctx, a.Log).Warn("automerge: let the head go", zap.String("task", t.Key), zap.Int("pr", number), zap.Error(err))
	}
}

// comment says body once for the key, which is reserved atomically before: a head
// that goes A, B, A does not repeat the comment for A. A failed comment gives back
// only its own reservation, also when ctx has ended, so a retry says it. A key that is
// taken may be of a comment that is being made now: who writes down that it was said has
// to hold the head or the pull request in the record, so that nobody else is at it.
func (a *Activity) comment(ctx context.Context, t *taskmodel.Task, key, body string) error {
	return a.commentBy(ctx, t, key, body, a.Tasks.Comment)
}

func (a *Activity) commentBy(ctx context.Context, t *taskmodel.Task, key, body string, by say) error {
	reserved, err := a.Said.Reserve(ctx, t.ID, key)
	if err != nil {
		return fmt.Errorf("reserve comment on %s: %w", t.Key, err)
	}
	if reserved {
		if cerr := by(ctx, t.ID, body); cerr != nil {
			if rerr := a.Said.Release(context.WithoutCancel(ctx), t.ID, key); rerr != nil {
				logctx.L(ctx, a.Log).Warn("automerge: give back the comment key", zap.Error(rerr))
			}
			return fmt.Errorf("comment on %s: %w", t.Key, cerr)
		}
	}
	return nil
}

// saveEntry writes entry into the task's record as it is now, unless another look
// is busy with the head or merged it.
func (a *Activity) saveEntry(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge) (saved bool, err error) {
	_, saved, err = delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool { return rec.Settle(entry) == nil })
	return saved, err
}

// sayKey names one comment: the whole entry but its time.
func sayKey(e *model.AutoMerge) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s|%s|%s", e.Repo, e.Number, e.SHA, e.Outcome, e.Reason)))
	return hex.EncodeToString(sum[:])
}
