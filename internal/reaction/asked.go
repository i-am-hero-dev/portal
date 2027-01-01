package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Asked lets the hub read the records of a task and take the verdict of the
// session that was asked.
type Asked struct {
	Records  AskedRecords
	Verdicts *Verdicts
}

// AskedRecords are the stored reviews that Asked reads and settles.
type AskedRecords interface {
	ByTask
	BackStands(ctx context.Context, taskID bson.ObjectID) (bool, error)
	Requests(ctx context.Context, taskID bson.ObjectID) ([]Record, error)
	Accept(ctx context.Context, id, runID bson.ObjectID) (bool, error)
	AnswerLate(ctx context.Context, id, runID, comment bson.ObjectID) (bool, error)
	Cancel(ctx context.Context, id, runID bson.ObjectID, why string) (bool, error)
}

// ByTask implements ByTask.
func (a Asked) ByTask(ctx context.Context, taskID bson.ObjectID) ([]Record, error) {
	return a.Records.ByTask(ctx, taskID)
}

// BackStands implements task.StandingBacks.
func (a Asked) BackStands(ctx context.Context, taskID bson.ObjectID) (bool, error) {
	return a.Records.BackStands(ctx, taskID)
}

// Requests lists the records of the task that sessions answer, for RequestOf and RequestTo.
func (a Asked) Requests(ctx context.Context, taskID bson.ObjectID) ([]Record, error) {
	return a.Records.Requests(ctx, taskID)
}

// Settle stores the verdict that answers the request. ErrReplaced: a newer commit came
// after the verdict was accepted. ErrUnread: the verdict was not taken and it is not known why.
func (a Asked) Settle(ctx context.Context, q *Request, rv *taskmodel.Review, round int) error {
	err := a.Verdicts.Settle(ctx, q.Record.ID, q.ID, rv, round)
	if !errors.Is(err, ErrNotWaiting) {
		return err
	}
	taken, terr := a.Records.AnswerLate(ctx, q.Record.ID, q.ID, q.Comment)
	if terr != nil {
		return fmt.Errorf("%w: %w", ErrUnread, terr)
	}
	if taken {
		return err
	}
	now, nerr := a.now(ctx, q)
	if nerr != nil {
		return fmt.Errorf("%w: %w", ErrUnread, nerr)
	}
	if now.RecordOnly() != "" {
		return ErrReplaced
	}
	return err
}

// ErrVerdictComes says that the review cannot be ended: its verdict is being stored.
var ErrVerdictComes = errx.Conflict("a verdict of this review is being stored right now. Look at the task, and when none is there in a minute, end the review again")

// Accept is called before anything of a verdict is stored. It returns the request,
// Cancelled when somebody ended it by now, Replaced when a newer commit came. When neither,
// nobody can end it for AnswerTime. Whether the record still waits for the verdict is
// decided by Settle.
func (a Asked) Accept(ctx context.Context, q *Request) (*Request, error) {
	ok, err := a.Records.Accept(ctx, q.Record.ID, q.ID)
	if err != nil {
		return nil, err
	}
	if ok {
		taken := *q
		taken.Replaced = false // its commit may be the current one again since q was read
		return &taken, nil
	}
	return a.now(ctx, q)
}

// now is a request that takes no verdict any more, as it is stored now.
func (a Asked) now(ctx context.Context, q *Request) (*Request, error) {
	late := *q
	late.Open = false
	rs, err := a.Records.Requests(ctx, q.Record.TaskID)
	if err != nil {
		return nil, err
	}
	if now := RequestOf(rs, q.ID.Hex()); now != nil {
		late.Record, late.Cancelled, late.Replaced = now.Record, now.Cancelled, now.Replaced
	}
	return &late, nil
}

// End cancels the request with that review id, because somebody ended the review: its verdict
// changes nothing any more, and the record looks for another reviewer. It returns the request
// when the record waited for it, else nil. A verdict that came first stays.
func (a Asked) End(ctx context.Context, taskID bson.ObjectID, reviewID string) (*Request, error) {
	rs, err := a.Records.Requests(ctx, taskID)
	if err != nil {
		return nil, err
	}
	q := RequestOf(rs, reviewID)
	if q == nil {
		return nil, nil //nolint:nilnil // it is no automatic review
	}
	ok, err := a.Records.Cancel(ctx, q.Record.ID, q.ID, "somebody ended its review")
	if err != nil {
		return nil, err
	}
	if !ok && q.Open {
		if rs, err = a.Records.Requests(ctx, taskID); err != nil {
			return nil, err
		}
		if now := RequestOf(rs, reviewID); now != nil && now.Open {
			return nil, ErrVerdictComes
		}
	}
	if !ok || !q.Open {
		return nil, nil //nolint:nilnil // nobody waited for it
	}
	return q, nil
}

// Request is one question to one session: Codex, or a hosted Claude one.
type Request struct {
	Record  *Record
	ID      bson.ObjectID // the review_id the session was given
	Session string
	AskedAt time.Time
	// Open: the verdict is still waited for.
	Open bool
	// Cancelled: see Attempt.Cancelled.
	Cancelled bool
	// Replaced: a newer commit came after this reviewer was asked. It stays so when the
	// commit is the current one again and has a new reviewer.
	Replaced bool
	// Comment holds the verdict that is being settled; set by who stored it.
	Comment bson.ObjectID
}

// RecordOnly says why a verdict of the request is a record alone, "" when it is not:
// somebody ended the review, or a newer commit replaced the one it reads.
func (q *Request) RecordOnly() string {
	switch {
	case q.Cancelled:
		return "somebody ended this review before its verdict came"
	case q.Replaced: // also a back on its own ok: a retired review changes no standing verdict
		return "a newer commit replaced the one that this review reads, or its pull request conflicts with its base"
	}
	return ""
}

// RequestOf finds the request with that review id among a task's records, nil
// when it is none of them. A verdict can thus only answer a review of the task
// it is posted on.
func RequestOf(rs []Record, reviewID string) *Request {
	for i := range rs {
		r := &rs[i]
		for n := range r.Attempts {
			if a := &r.Attempts[n]; a.Session != "" && a.RunID.Hex() == reviewID {
				return requestOf(r, a)
			}
		}
		for n := range r.Earlier {
			if a := &r.Earlier[n]; a.Session != "" && a.RunID.Hex() == reviewID {
				return over(r, a)
			}
		}
	}
	return nil
}

// RequestTo finds the request to the session that a verdict without a review id
// answers: the one that is open, else the one that was asked last, because a late
// verdict must change nothing. Of several open ones it names none: which one is
// meant is not known. rs are the newest first.
func RequestTo(rs []Record, session string) (q *Request, several bool) {
	// From the oldest to the newest, so that of two asked at the same time the later wins.
	for i := range slices.Backward(rs) {
		for n := range rs[i].Earlier {
			if a := &rs[i].Earlier[n]; a.Session == session {
				q = later(q, over(&rs[i], a))
			}
		}
	}
	for i := range slices.Backward(rs) {
		for n := range rs[i].Attempts {
			if rs[i].Attempts[n].Session != session {
				continue
			}
			now := requestOf(&rs[i], &rs[i].Attempts[n])
			if now.Open && q != nil && q.Open {
				return nil, true
			}
			q = later(q, now)
		}
	}
	return q, false
}

// later is the open one of two requests, else the one that was asked last: a record that is
// older can have been asked for again. Of two from the same time it is b.
func later(a, b *Request) *Request {
	if a == nil || b.Open || !a.Open && !b.AskedAt.Before(a.AskedAt) {
		return b
	}
	return a
}

func requestOf(r *Record, a *Attempt) *Request {
	return &Request{Record: r, ID: a.RunID, Session: a.Session, AskedAt: a.StartedAt, Open: waits(r, a), Cancelled: a.Cancelled, Replaced: r.Stale}
}

// over is a request from before its record was replaced and came back.
func over(r *Record, a *Attempt) *Request {
	q := requestOf(r, a)
	q.Open, q.Replaced = false, true
	return q
}

func waits(r *Record, a *Attempt) bool {
	return r.State == StateRequested && !r.Stale && a.Problem == ""
}
