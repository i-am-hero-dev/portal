package mcpserver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

var rrSHA, rrOther = strings.Repeat("a", 40), strings.Repeat("b", 40)

// rrCaller is the actor id of the reviewer who calls.
const rrCaller = "tok-work#7-100-5"

// rrRig is a rig with WORK-1 in review, its comments and the records of its review.
type rrRig struct {
	*rig
	handoffs *taskmocks.Handoffs
	// said are the comments of WORK-1, stored the verdicts that the tool saved.
	said   []*taskmodel.Comment
	stored []*taskmodel.Review
	last   bson.ObjectID // the comment of the newest stored verdict
}

func newRoundRig(t *testing.T) *rrRig {
	t.Helper()
	r := &rrRig{rig: newRig(t), handoffs: taskmocks.NewHandoffs(t)}
	r.work.Status = taskmodel.StatusReview
	r.caller.ID = rrCaller // a process that names itself, so its verdict is of a known reviewer
	r.cfg.Handoffs = r.handoffs
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).RunAndReturn(func(context.Context, string) ([]*taskmodel.Comment, error) {
		return r.said, nil
	}).Maybe()
	return r
}

// stores expects one verdict to be saved.
func (r *rrRig) stores() {
	r.comments.CommentService.EXPECT().CreateReview(mock.Anything, r.work.ID.Hex(), mock.Anything).RunAndReturn(func(ctx context.Context, _ string, v *taskmodel.Review) (*taskmodel.Comment, error) {
		c := &taskmodel.Comment{ID: bson.NewObjectID(), TaskID: r.work.ID, AuthorID: actor.FromContext(ctx, "").ID, Review: v, CreatedAt: utc.Now()}
		r.last = c.ID
		r.stored, r.said = append(r.stored, v), append(r.said, c)
		return c, nil
	}).Once()
}

// theVerdict matches the comment of the verdict just stored, and no earlier one.
func (r *rrRig) theVerdict() any {
	return mock.MatchedBy(func(id bson.ObjectID) bool { return !id.IsZero() && id == r.last })
}

// holds puts a review of sha in progress on WORK-1 and returns its id.
func (r *rrRig) holds(sha, session string) string {
	h := &taskmodel.ReviewHold{ID: bson.NewObjectID(), SHA: sha, Reviewer: "Codex", SessionID: session, StartedAt: utc.Now(), ExpiresAt: utc.Now().Add(time.Hour)}
	r.work.ReviewHold = h
	return h.ID.Hex()
}

// ends expects the review id to be answered; its commit is then written on the verdict.
func (r *rrRig) ends(id string) {
	r.handoffs.EXPECT().AnswerReview(mock.Anything, r.work.ID.Hex(), id, r.theVerdict()).Return(nil).Once()
}

// namesCommit expects the commit to be written on the verdict just stored.
func (r *rrRig) namesCommit(sha string) {
	r.comments.CommentService.EXPECT().SetReviewSHA(mock.Anything, r.theVerdict(), sha).RunAndReturn(func(context.Context, bson.ObjectID, string) error {
		r.stored[len(r.stored)-1].SHA = sha
		return nil
	}).Once()
}

// starts expects one review to be recorded and keeps what the tool asked for.
func (r *rrRig) starts(got **task.ReviewStartInput) {
	r.handoffs.EXPECT().StartReview(mock.Anything, r.work.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in *task.ReviewStartInput) (*taskmodel.ReviewHold, error) {
		*got = in
		id := in.ID
		if id.IsZero() {
			id = bson.NewObjectID()
			in.ID = id
		}
		return &taskmodel.ReviewHold{ID: id, SHA: in.SHA, Reviewer: in.Reviewer, SessionID: in.SessionID, PR: in.PR, Again: in.Again, StartedAt: utc.Now(), ExpiresAt: utc.Now().Add(time.Hour)}, nil
	}).Once()
}

// runsAs makes the calls those of the hosted run that reviews WORK-1 for the review id.
func (r *rrRig) runsAs(runID bson.ObjectID, reviewID string) {
	tok := &tokenmodel.Token{
		RunID: runID.Hex(), RunRole: tokenmodel.RoleReviewer, TaskID: r.work.ID.Hex(), TaskKey: r.work.Key, ProjectID: r.project.ID.Hex(),
		Scopes: []string{tokenmodel.ScopeTasksRead, tokenmodel.ScopeTasksWrite}, ReviewKeys: []string{r.work.Key}, ReviewID: reviewID,
	}
	r.as = func(ctx context.Context) context.Context { return tokenhandlers.WithToken(ctx, tok) }
}

func (r *rrRig) hosted(h mcpserver.HostedReviews) func(*mcpserver.Server) {
	return func(s *mcpserver.Server) { s.WithHostedReviews(h) }
}

// rrStarted keeps what the hosted reviews were asked to start.
func rrStarted(got *[]*runner.CommitReviewStart) func(context.Context, *runner.CommitReviewStart) error {
	return func(_ context.Context, in *runner.CommitReviewStart) error {
		*got = append(*got, in)
		return nil
	}
}

func rrPoint(severity, what string) map[string]any {
	return map[string]any{"likelihood": "now", "severity": severity, "where": "a.go:1", "what": what, "reached": "a user opens the page and sees it"}
}

// rrVerdict are the arguments of a verdict on WORK-1.
func rrVerdict(verdict string, more map[string]any, points ...map[string]any) map[string]any {
	out := map[string]any{"task_key": "WORK-1", "verdict": verdict, "summary": "read it"}
	if len(points) > 0 {
		out["points"] = points
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func rrStart(sha, reviewer string, more map[string]any) map[string]any {
	out := map[string]any{"task_key": "WORK-1", "sha": sha, "reviewer": reviewer}
	for k, v := range more {
		out[k] = v
	}
	return out
}

// rrBack is a stored back on sha with one blocker, given an hour ago.
func rrBack(sha, what string) *taskmodel.Comment {
	return &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: "tok#codex-1", CreatedAt: utc.Now().Add(-time.Hour), Review: &taskmodel.Review{
		Verdict: taskmodel.ReviewBack, SHA: sha, Points: []taskmodel.ReviewPoint{{Likelihood: "now", Severity: taskmodel.SeverityBlocker, What: what}},
	}}
}

func (r *rrRig) merging(m mcpserver.Merges) func(*mcpserver.Server) {
	return func(s *mcpserver.Server) { s.WithMerges(m) }
}

func rrToWork(in *task.UpdateInput) bool {
	return in.Status != nil && *in.Status == taskmodel.StatusInProgress
}

func (r *rrRig) orchestrating(o mcpserver.Orchestrators) func(*mcpserver.Server) {
	return func(s *mcpserver.Server) { s.WithOrchestrators(o) }
}
