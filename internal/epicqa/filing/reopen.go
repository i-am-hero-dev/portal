package filing

import (
	"context"
	"crypto/sha256"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// reopenDue reports whether the subtask of a carried defect still has to be reopened, and
// how often it had moved when the round started. A subtask of the contract was done then.
func reopenDue(r *model.Round, t *taskmodel.Task, rec model.Filing) (moves int, due bool) {
	if !rec.Carried || rec.Kind != model.KindDefect || t.DeletedAt != nil || t.Status == taskmodel.StatusCancelled || t.QAReopenedBy(r.ID) != nil {
		return 0, false
	}
	for _, c := range r.Contract.Children {
		if c.Key == t.Key {
			// Moved since and not done: somebody else reopened it, and there is nothing to do
			// but the round counts as replaced, so the record is cancelled.
			return c.Moves, t.Status == taskmodel.StatusDone || t.Round() != c.Moves
		}
	}
	return 0, false
}

// reopen moves the done subtask back to todo, once for the round, and files the record.
// The record is marked as owing first; a settled one moves nothing. When somebody moved the
// subtask meanwhile, the record stays pending: the next look finds the round replaced.
func (f *Filer) reopen(ctx context.Context, r *model.Round, t *taskmodel.Task, rec model.Filing) error {
	moves, due := reopenDue(r, t, rec)
	if due {
		held, err := f.Rounds.Owe(ctx, r.ID, rec.Key, t.ID)
		if err != nil || !held {
			return err
		}
		if t, err = f.Tasks.ReopenForQA(ctx, t.ID, r.ID, moves); err != nil {
			return err
		}
		if t.QAReopenedBy(r.ID) == nil {
			return nil
		}
	}
	return f.filed(ctx, r, t, rec)
}

func (f *Filer) filed(ctx context.Context, r *model.Round, t *taskmodel.Task, rec model.Filing) error {
	// A marked task owes, also when its record was never marked as owing: Sent says what is done.
	owed := t.QAReopenedBy(r.ID) != nil
	return f.settle(ctx, r, rec.Key, &model.Filing{State: model.FilingFiled, TaskID: &t.ID, Owed: owed})
}

// commentID is the one id of the comment of a round about a key; it keeps the time part
// of the round, as an id made by the database has one.
func commentID(round bson.ObjectID, key string) bson.ObjectID {
	sum := sha256.Sum256(append(append([]byte("qa reopen "), round[:]...), key...))
	id := round
	copy(id[4:], sum[:])
	return id
}
