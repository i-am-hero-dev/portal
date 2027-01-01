package mcpserver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	aemocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// rvSHA is the commit of WORK-1 under review.
const rvSHA = "a1b2c3d400112233445566778899aabbccddeeff"

// rvCodex is the Codex session that reviews are asked of.
const rvCodex = "codex-0199-ab"

// rvRig is the rig of review_task and start_review: WORK-1 is in review, said are its
// comments, and every verdict that a test lets be stored is kept in stored.
type rvRig struct {
	*rig
	handoffs *taskmocks.Handoffs
	said     []*taskmodel.Comment
	stored   *rvStored
}

// rvStored is the verdict that the tool asked to store, and who it stored it as.
type rvStored struct {
	review *taskmodel.Review
	author string
	id     bson.ObjectID
}

func newRVRig(t *testing.T) *rvRig {
	t.Helper()
	v := &rvRig{rig: newRig(t), handoffs: taskmocks.NewHandoffs(t), stored: &rvStored{}}
	v.cfg.Handoffs = v.handoffs
	v.work.Status = taskmodel.StatusReview
	v.caller.ID = "tok-work#7-100-5"
	v.comments.CommentService.EXPECT().ListByTask(mock.Anything, v.work.ID.Hex()).
		RunAndReturn(func(context.Context, string) ([]*taskmodel.Comment, error) { return v.said, nil }).Maybe()
	return v
}

// stores expects one stored verdict.
func (v *rvRig) stores() *rvStored {
	v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).
		RunAndReturn(func(ctx context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
			*v.stored = rvStored{review: r, author: actor.FromContext(ctx, "u1").ID, id: bson.NewObjectID()}
			return &taskmodel.Comment{ID: v.stored.id, AuthorID: v.stored.author, Type: taskmodel.CommentReview, Review: r}, nil
		}).Once()
	return v.stored
}

// held puts a review of the commit in progress on WORK-1 and returns its id.
func (v *rvRig) held(sha string) string {
	now := utc.Now()
	v.work.ReviewHold = &taskmodel.ReviewHold{ID: bson.NewObjectID(), SHA: sha, Reviewer: "Opus", StartedAt: now, ExpiresAt: now.Add(time.Hour)}
	return v.work.ReviewHold.ID.Hex()
}

// theVerdict matches the comment of the stored verdict.
func (v *rvRig) theVerdict() any {
	return mock.MatchedBy(func(id bson.ObjectID) bool { return !id.IsZero() && id == v.stored.id })
}

// answered expects the end of the review id by the stored verdict, which gets the commit.
func (v *rvRig) answered(id, sha string) {
	v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, v.theVerdict()).Return(nil).Once()
	v.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, v.theVerdict(), sha).Return(nil).Once()
}

// verdict is the arguments of one review_task on WORK-1; a back has one blocker.
func (v *rvRig) verdict(id, verdict string) map[string]any {
	args := map[string]any{"task_key": "WORK-1", "verdict": verdict, "summary": "read it"}
	if id != "" {
		args["review_id"] = id
	}
	if verdict == taskmodel.ReviewBack {
		args["points"] = rvFinding("blocker", "the empty name is accepted")
	}
	return args
}

func rvFinding(severity, what string) []map[string]any {
	return []map[string]any{{"likelihood": "now", "severity": severity, "where": "a.go:1", "what": what, "reached": "a user opens the page and sees it"}}
}

// sentBack expects the move to in_progress that a back makes.
func (v *rvRig) sentBack() {
	v.tasks.Service.EXPECT().Update(mock.Anything, v.work.ID.Hex(), mock.Anything).
		RunAndReturn(func(context.Context, string, *task.UpdateInput) (*taskmodel.Task, error) {
			v.work.Status = taskmodel.StatusInProgress
			c := *v.work
			return &c, nil
		}).Once()
}

// sessions is the session list: the rows that the hooks reported.
func (v *rvRig) sessions(rows ...eventmodel.SessionRow) {
	list := aemocks.NewSessionList(v.t)
	list.EXPECT().ListSessions(mock.Anything).Return(rows, nil).Maybe()
	list.EXPECT().GetSession(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) (*eventmodel.SessionRow, error) {
		for i := range rows {
			if strings.EqualFold(rows[i].SessionID, id) {
				return &rows[i], nil
			}
		}
		return nil, agentevent.ErrSessionNotFound
	}).Maybe()
	v.cfg.Sessions = list
}

// asked wires the automatic reviews: records are those of WORK-1, and a verdict of an
// open one is accepted.
func (v *rvRig) asked(records ...reaction.Record) *mocks.Reactions {
	rs := mocks.NewReactions(v.t)
	rs.EXPECT().Requests(mock.Anything, v.work.ID).Return(records, nil).Maybe()
	rs.EXPECT().ByTask(mock.Anything, v.work.ID).Return(records, nil).Maybe()
	rs.EXPECT().Told(mock.Anything, v.work.ID, mock.Anything).Return(nil).Maybe()
	v.cfg.Reactions = rs
	return rs
}

// rvRecord is an automatic Codex review of rvSHA that was asked of rvCodex under id.
func (v *rvRig) rvRecord(holds string) (reaction.Record, string) {
	id := bson.NewObjectID()
	return reaction.Record{
		ID: bson.NewObjectID(), TaskID: v.work.ID, TaskKey: "WORK-1", Repo: "acme/app", SHA: rvSHA, Review: tasktier.ReviewCodex,
		Holds: holds, State: reaction.StateRequested, CreatedAt: utc.Now(),
		Attempts: []reaction.Attempt{{RunID: id, Session: rvCodex, StartedAt: utc.Now()}},
	}, id.Hex()
}

// asCodex makes the calls those of a client that names its session by session_id alone.
func (v *rvRig) asCodex() {
	v.caller.ID = "tok-codex"
	v.sessions(eventmodel.SessionRow{Session: eventmodel.Session{SessionID: rvCodex}})
}

// settles expects the accept of the verdict that answers rec, and its settling, to which
// the record answers err.
func (v *rvRig) settles(rs *mocks.Reactions, rec reaction.Record, verdict string, err error) {
	rs.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, q *reaction.Request) (*reaction.Request, error) { return q, nil }).Once()
	rs.EXPECT().Settle(mock.Anything, answerTo(&rec), saysOf(verdict, rec.SHA), v.work.Round()).Return(err).Once()
}

// leaves expects the end of the review that rec asked for, without its commit when the
// verdict is late, and the commit on a verdict that counts.
func (v *rvRig) leaves(rec reaction.Record, late bool) {
	id := rec.Attempts[0].RunID.Hex()
	if late {
		v.handoffs.EXPECT().EndReview(mock.Anything, v.work.ID.Hex(), id).Return(nil).Once()
		return
	}
	v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, v.theVerdict()).Return(nil).Once()
	v.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, v.theVerdict(), rec.SHA).Return(nil).Once()
}

// rvAccept is what the record answers to the accept of a verdict: ended says that
// somebody ended the review after it was looked up.
func rvAccept(ended bool) func(context.Context, *reaction.Request) (*reaction.Request, error) {
	return func(_ context.Context, q *reaction.Request) (*reaction.Request, error) {
		late := *q
		if ended {
			late.Open, late.Cancelled = false, true
		}
		return &late, nil
	}
}

const rvHour = time.Hour

// rvByRun makes the calls those of a run that iamhero started, with its token.
func (v *rvRig) rvByRun(tok *apitokenmodel.Token) {
	tok.Scopes = append([]string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite}, tok.Scopes...)
	v.as = func(ctx context.Context) context.Context { return tokenhandlers.WithToken(ctx, tok) }
}

// delivery wires the delivery record of WORK-1, nil for a task that has none, and what
// the commit under review is to it.
func (v *rvRig) delivery(rec *deliverymodel.Delivery, of delivery.Belongs) *mocks.Deliveries {
	d := mocks.NewDeliveries(v.t)
	var err error
	if rec == nil {
		err = delivery.ErrNotFound
	}
	d.EXPECT().Get(mock.Anything, v.work.ID).Return(rec, err).Maybe()
	d.EXPECT().CheckHead(mock.Anything, v.work.ID, mock.Anything).Return(nil).Maybe()
	d.EXPECT().Whose(mock.Anything, v.work.ID, mock.Anything, mock.Anything).Return(of, nil).Maybe()
	v.cfg.Deliveries = d
	return d
}

// startArgs are those of one start_review of rvSHA on WORK-1.
func rvStartArgs(reviewer, session string) map[string]any {
	args := map[string]any{"task_key": "WORK-1", "sha": rvSHA, "reviewer": reviewer}
	if session != "" {
		args["session_id"] = session
	}
	return args
}

// rvStarted is the review that the task service stores for in.
func rvStarted(in *task.ReviewStartInput) *taskmodel.ReviewHold {
	now := utc.Now()
	id := in.ID
	if id.IsZero() {
		id = bson.NewObjectID()
	}
	return &taskmodel.ReviewHold{ID: id, SHA: in.SHA, Reviewer: in.Reviewer, Model: in.Model, SessionID: in.SessionID, StartedAt: now, ExpiresAt: now.Add(rvHour)}
}

// starts expects one start of a review of WORK-1 and returns what the tool asked for.
func (v *rvRig) starts() *task.ReviewStartInput {
	got := &task.ReviewStartInput{}
	v.handoffs.EXPECT().StartReview(mock.Anything, v.work.ID.Hex(), mock.Anything).
		RunAndReturn(func(_ context.Context, _ string, in *task.ReviewStartInput) (*taskmodel.ReviewHold, error) {
			hold := rvStarted(in)
			*got = *in
			got.ID = hold.ID
			return hold, nil
		}).Once()
	return got
}
