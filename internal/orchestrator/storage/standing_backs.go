package storage

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// standing is a back that nobody handed the task over after: of a review, or of a conflict.
type standing struct {
	id      bson.ObjectID
	at      time.Time
	verdict *taskmodel.Comment // nil for a conflict: no review said it
}

// standingBacks finds, of each task, the newest verdict where it is a back and nobody handed
// the task over again, else the move for a conflict that nobody handed it over after.
func (e *Events) standingBacks(ctx context.Context, tasks []*taskmodel.Task) (map[bson.ObjectID]*standing, error) {
	out := map[bson.ObjectID]*standing{}
	if len(tasks) == 0 {
		return out, nil
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	rows, err := e.reviewsAndReports(ctx, ids)
	if err != nil {
		return nil, err
	}
	of := map[bson.ObjectID][]*taskmodel.Comment{}
	for i := range rows {
		of[rows[i].TaskID] = append(of[rows[i].TaskID], &rows[i])
	}
	heads, err := e.openHeads(ctx, ids)
	if err != nil {
		return nil, err
	}
	for id, said := range of {
		if last := standingVerdict(said, heads[id]); last != nil {
			out[id] = &standing{id: last.ID, at: last.Published(), verdict: last}
		}
	}
	// Read here: not every caller has the history of its tasks.
	moved, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "statusHistory.conflictBack", Value: true}},
		"status", "heldFrom", "statusHistory")
	if err != nil {
		return nil, err
	}
	for i := range moved {
		if at, ok := moved[i].ConflictBack(); ok && out[moved[i].ID] == nil {
			out[moved[i].ID] = &standing{id: conflictID(moved[i].ID, at), at: at}
		}
	}
	return out, nil
}

// standingVerdict is the back that stands: the newest verdict, with no hand-over after it
// but one that fixed nothing (model.UnfixedBack), or one behind an ok that does not answer
// it (model.StandingBack). heads are those of the open pull requests.
func standingVerdict(said []*taskmodel.Comment, heads []string) *taskmodel.Comment {
	last, _, again := taskmodel.LastVerdict(said)
	if last == nil {
		return nil
	}
	if last.Review.Verdict != taskmodel.ReviewBack {
		for _, head := range heads {
			if back := taskmodel.StandingBack(said, head); back != nil {
				return back
			}
		}
		return nil
	}
	if again {
		last, _ = taskmodel.UnfixedBack(said, heads, nil)
	}
	return last
}

// openHeads are the last commits of the tasks' own open pull requests.
func (e *Events) openHeads(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID][]string, error) {
	recs, err := e.records.OpenPRsOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the open pull requests of the backs: %w", err)
	}
	out := map[bson.ObjectID][]string{}
	for i := range recs {
		for _, pr := range recs[i].OwnPRs() {
			out[recs[i].TaskID] = append(out[recs[i].TaskID], pr.HeadSHA)
		}
	}
	return out, nil
}

// conflictID names a conflict back as a comment names one of a review: the same for every
// look, with the time of the back in it.
func conflictID(task bson.ObjectID, at time.Time) bson.ObjectID {
	sum := sha256.Sum256([]byte("conflict back\x00" + task.Hex() + "\x00" + strconv.FormatInt(at.UnixMilli(), 10)))
	id := bson.NewObjectIDFromTimestamp(at)
	copy(id[4:], sum[:])
	return id
}

// saidBacks are the verdicts of the backs that a review made.
func saidBacks(backs map[bson.ObjectID]*standing) map[bson.ObjectID]*taskmodel.Comment {
	out := map[bson.ObjectID]*taskmodel.Comment{}
	for id, b := range backs {
		if b.verdict != nil {
			out[id] = b.verdict
		}
	}
	return out
}
