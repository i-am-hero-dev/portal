package mcpserver

import (
	"context"
	"errors"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// okStands keeps the ok that the commit has from another reviewer when the verdict r
// brings nothing that takes it away: the points of r become follow-ups. Any verdict at a
// commit that is not work of t it sets aside, also a back that is an ok now. note says so to
// the reviewer, "" when r counts as it is. commitOnly: the review was started for the release
// alone, and stays that whatever the commit is to t by now. ctx acts as the reviewer.
func (s *Server) okStands(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, sha string, commitOnly bool) (note string, err error) {
	if sha != "" {
		if note, err = s.setAside(ctx, t, r, sha, commitOnly); err != nil || r.Foreign {
			return note, err
		}
	}
	if r.Turned() {
		return s.backStands(ctx, t, r, sha)
	}
	if r.Verdict == taskmodel.ReviewOK {
		if len(r.FollowUps) > 0 {
			if note, err = s.keepsAnotherBack(ctx, t, r, sha); err != nil || note != "" {
				return note, err
			}
		}
		return s.saysBackStands(ctx, t, r, sha)
	}
	if r.Verdict != taskmodel.ReviewBack || sha == "" || s.cfg.FollowUps == nil {
		return "", nil
	}
	author := actor.FromContext(ctx, tenant.Get(ctx)).ID
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return "", err
	}
	if strings.Contains(author, "#codex-") {
		ended, missed, merr := s.missedCodex(ctx, t, sha)
		if merr != nil {
			return "", merr
		}
		if missed {
			if own := taskmodel.OwnCodexVerdict(comments, sha, ended); own == nil || !own.Review.Accepts() {
				return "", nil // no ok of another model can stand in for this verdict
			}
		}
	}
	if !r.StandsBeside(comments, sha, author) {
		return "", nil
	}
	return "the commit has an ok of another reviewer already, and no point is a blocker or a should that is still open: that ok stands, and the points are follow_ups now", nil
}

// saysBackStands tells the reviewer that their ok does not answer the back of another one.
func (s *Server) saysBackStands(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, sha string) (string, error) {
	if sha == "" {
		return "", nil
	}
	comments, err := s.history(ctx, t)
	if err != nil {
		return "", err
	}
	who := actor.FromContext(ctx, tenant.Get(ctx))
	mine := &taskmodel.Comment{AuthorID: who.ID, AuthorType: string(who.Type), Review: r, CreatedAt: utc.Now()}
	given := *r // it has no commit yet
	given.SHA, mine.Review = sha, &given
	if taskmodel.StandingBack(append(comments, mine), sha) == nil {
		return "", nil
	}
	return "another reviewer sent this commit back and that still stands: this ok does not merge it. It takes their own ok, that of a person, or a new commit", nil
}

// keepsAnotherBack: an ok that the round limit asked for leaves another reviewer's back.
func (s *Server) keepsAnotherBack(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, sha string) (string, error) {
	comments, err := s.history(ctx, t)
	if err != nil {
		return "", err
	}
	if r.LeavesBack(taskmodel.VerdictsNow(comments, sha), sha, actor.FromContext(ctx, tenant.Get(ctx)).ID) {
		return "the back of another reviewer on this work stands: this ok is kept as a record beside it", nil
	}
	return "", nil
}

// turnedNote says to the reviewer why their back is no back.
const turnedNote = "all that this back has against the work is marked new_case or is a follow-up too, so it is taken as an ok and those findings as follow_ups"

// backStands keeps the back of another reviewer when r is an ok only because its own
// points were new cases.
func (s *Server) backStands(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, sha string) (string, error) {
	comments, err := s.history(ctx, t)
	if err != nil {
		return "", err
	}
	if r.LeavesBack(comments, sha, actor.FromContext(ctx, tenant.Get(ctx)).ID) {
		return turnedNote + ". The back of another reviewer stands, so this one decides nothing", nil
	}
	return turnedNote, nil
}

// setAside makes r a record alone when the commit is not work of t, see okStands.
func (s *Server) setAside(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, sha string, commitOnly bool) (note string, err error) {
	of := belongs{onMain: true}
	if !commitOnly {
		if of, err = s.whose(ctx, t, sha); err != nil || of.own {
			return "", err
		}
	}
	if r.SetAside(); r.Turned() {
		note = turnedNote + ". "
	}
	if !of.onMain {
		return note + of.why + ": this verdict is kept as a record and changes neither the status nor the merge of " + t.Key, nil
	}
	if r.Turned() {
		comments, lerr := s.history(ctx, t)
		if lerr != nil {
			return "", lerr
		}
		if r.LeavesBack(comments, sha, actor.FromContext(ctx, tenant.Get(ctx)).ID) {
			return note + "The back of another reviewer stands, so this one decides nothing", nil
		}
	}
	r.About = sha
	return note + "this verdict is about the commit " + sha[:min(8, len(sha))] + " of the main branch alone: the release reads it, and " + t.Key + " stays as it is", nil
}

// belongs is what a commit is to a task. why says in words that it is not its own.
type belongs struct {
	own, onMain bool
	why         string
}

// whose tells whether the commit is work of t. One of main that names t, or that names no
// task and is judged alone, is not: a review of it is about the commit, for the release.
func (s *Server) whose(ctx context.Context, t *taskmodel.Task, sha string) (belongs, error) {
	if s.cfg.Deliveries == nil {
		return belongs{own: true}, nil
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return belongs{}, err
	}
	of, err := s.cfg.Deliveries.Whose(ctx, t.ID, taskmodel.ReportedCommits(comments), sha)
	if err != nil || of.Own {
		return belongs{own: of.Own}, err
	}
	onMain := of.OnMain
	if !onMain {
		onMain, err = s.askStanding(t, sha, func(st *release.Standing) bool { return st.Alone || slices.Contains(st.Own, t.Key) })(ctx)
		if err != nil {
			return belongs{}, err
		}
	}
	why := "the commit " + sha[:min(8, len(sha))] + " is not known as work of " + t.Key + ": no report of it names the full id, and it is not the last commit of its pull request"
	if of.Of != "" {
		why += ". It is on the branch of " + of.Of
	}
	return belongs{onMain: onMain, why: why}, nil
}

// mayStart refuses a review of a commit that is not work of t. One of the main branch
// may start until it has a verdict, and then while the release still waits for a review of it;
// again: the caller asks for one more on purpose. commitOnly: the review is of such a commit.
func (s *Server) mayStart(ctx context.Context, t *taskmodel.Task, sha string, codex, again bool) (commitOnly bool, err error) {
	of, err := s.whose(ctx, t, sha)
	if err != nil || of.own {
		return false, err
	}
	if !of.onMain {
		return false, errx.Conflict(of.why + ". Review the last commit of its own pull request. If the commit is its work, name its full id in report_progress first, or try again in a minute when it was just pushed")
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return false, err
	}
	if again || !slices.ContainsFunc(comments, func(c *taskmodel.Comment) bool { return c.Review != nil && strings.EqualFold(c.Review.About, sha) }) {
		return true, nil
	}
	if waits, serr := s.askStanding(t, sha, func(st *release.Standing) bool { return st.Lacks(t.Key, codex) })(ctx); serr != nil || waits {
		return true, serr
	}
	return false, errx.Conflict("nothing new to review: the commit " + sha[:min(8, len(sha))] + " of the main branch has its verdict")
}

// leaveReview frees the task of the review in progress that c answers. A verdict that
// names no commit ends it without one.
func (s *Server) leaveReview(ctx context.Context, t *taskmodel.Task, review bson.ObjectID, c *taskmodel.Comment, late bool) {
	if s.cfg.Handoffs == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	var err error
	if late {
		err = s.cfg.Handoffs.EndReview(ctx, t.ID.Hex(), review.Hex())
	} else {
		err = s.cfg.Handoffs.AnswerReview(ctx, t.ID.Hex(), review.Hex(), c.ID)
	}
	if err != nil && !errors.Is(err, task.ErrReviewNotCurrent) {
		logctx.L(ctx, s.cfg.Logger).Warn("review in progress not ended", zap.String("task", t.Key), zap.Error(err))
	}
}

// tellReactions wakes the automatic reviews of the commit that wait for this verdict.
// They look by themselves too, only later.
func (s *Server) tellReactions(ctx context.Context, t *taskmodel.Task, sha string) {
	if s.cfg.Reactions == nil || sha == "" {
		return
	}
	if err := s.cfg.Reactions.Told(context.WithoutCancel(ctx), t.ID, sha); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("waiting reviews not told of the verdict", zap.String("task", t.Key), zap.Error(err))
	}
}

// joinNotes makes one note of those that say something.
func joinNotes(notes ...string) string {
	return strings.Join(slices.DeleteFunc(notes, func(n string) bool { return n == "" }), "; ")
}
