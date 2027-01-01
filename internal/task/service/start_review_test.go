package service

import (
	"context"
	"strings"
	"testing"
	"time"

	servicemocks "iamhero.dev/internal/task/service/mocks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var startSHA = "a1b2c3d4" + strings.Repeat("1", 32)

// startRig is the hand-off service over mocks of its storage, with the task DEMO-1 in review.
type startRig struct {
	t        *testing.T
	ctx      context.Context
	task     *model.Task
	storage  *taskmocks.HandoffStorage
	verdicts *servicemocks.CommitVerdicts
	s        *HandoffService
}

func newStartRig(t *testing.T) *startRig {
	r := &startRig{
		t: t, ctx: tenant.Set(t.Context(), "acme"), task: &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusReview},
		storage: taskmocks.NewHandoffStorage(t), verdicts: servicemocks.NewCommitVerdicts(t),
	}
	pub := eventmocks.NewPublisher(t)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	r.storage.EXPECT().FindByID(mock.Anything, r.task.ID).Return(r.task, nil).Maybe()
	r.s = NewHandoffService(r.storage, r.verdicts, pub, nil, zap.NewNop())
	return r
}

func (r *startRig) says(comments ...*model.Comment) {
	r.verdicts.EXPECT().FindReviewVerdicts(mock.Anything, []bson.ObjectID{r.task.ID}).Return(comments, nil)
}

func (r *startRig) start(in task.ReviewStartInput) (*model.ReviewHold, error) {
	if in.SHA == "" {
		in.SHA = startSHA
	}
	if in.Reviewer == "" {
		in.Reviewer = "Opus"
	}
	return r.s.StartReview(r.ctx, r.task.ID.Hex(), &in)
}

func said(verdict, sha, author string, ago time.Duration) *model.Comment {
	return &model.Comment{ID: bson.NewObjectID(), AuthorID: author, CreatedAt: utc.Now().Add(-ago), Review: &model.Review{Verdict: verdict, SHA: sha}}
}

// A commit that has its verdict is not read again: whatever came at other commits, unless
// the release needs one more, or a reason is given for another review.
func TestStartReview_ACommitWithItsVerdict(t *testing.T) {
	other := strings.Repeat("d", 40)
	ok, back := said(model.ReviewOK, startSHA, "codex", time.Hour), said(model.ReviewBack, startSHA, "codex", time.Hour)
	elsewhere := said(model.ReviewOK, other, "codex", time.Minute)
	covers := func(context.Context, string) (bool, error) { return true, nil }
	lacks := func(context.Context) (bool, error) { return true, nil }
	codexNeeded := func(context.Context) (bool, time.Time, error) { return true, time.Time{}, nil }
	for name, tc := range map[string]struct {
		said []*model.Comment
		in   task.ReviewStartInput
		want error
		text string
	}{
		"an ok":                               {said: []*model.Comment{ok}, want: task.ErrAlreadyReviewed, text: "DEMO-1 has a verdict (ok) at a1b2c3d4 from "},
		"named in capitals":                   {said: []*model.Comment{ok}, in: task.ReviewStartInput{SHA: strings.ToUpper(startSHA)}, want: task.ErrAlreadyReviewed},
		"a back":                              {said: []*model.Comment{back}, want: task.ErrAlreadyReviewed, text: "nothing new to review"},
		"a back, an ok elsewhere":             {said: []*model.Comment{back, elsewhere}, want: task.ErrAlreadyReviewed, text: "(back)"},
		"again":                               {said: []*model.Comment{ok}, in: task.ReviewStartInput{Again: "the day is over"}},
		"again after this verdict":            {said: []*model.Comment{back}, in: task.ReviewStartInput{Again: "the spec changed", After: back.ID}},
		"another one is the newest":           {said: []*model.Comment{back}, in: task.ReviewStartInput{Again: "the spec changed", After: ok.ID}, want: task.ErrHandoffChanged},
		"after silence, a verdict arrived":    {said: []*model.Comment{ok}, in: task.ReviewStartInput{Again: "fixed", OnlyUnread: true}, want: task.ErrHandoffChanged},
		"after silence, an ok that was ended": {said: []*model.Comment{ok, said(model.ReviewBack, "", "claude", time.Minute)}, in: task.ReviewStartInput{Again: "fixed", OnlyUnread: true}, want: task.ErrHandoffChanged},
		"after silence, still no verdict":     {in: task.ReviewStartInput{Again: "fixed", OnlyUnread: true}},
		"a verdict covers it":                 {said: []*model.Comment{elsewhere}, in: task.ReviewStartInput{Covers: covers}, want: task.ErrAlreadyReviewed},
		"covered, the release waits":          {said: []*model.Comment{elsewhere}, in: task.ReviewStartInput{Covers: covers, Lacking: lacks}},
		"only Codex counts":                   {said: []*model.Comment{ok}, in: task.ReviewStartInput{ByCodex: true, CodexNeeded: codexNeeded}, text: ""},
		"a verdict of first digits":           {said: []*model.Comment{said(model.ReviewOK, startSHA[:8], "codex", time.Hour)}},
		"an ok, then a back without a commit": {said: []*model.Comment{ok, said(model.ReviewBack, "", "claude", time.Minute)}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newStartRig(t)
			r.says(tc.said...)
			if tc.want == nil {
				r.storage.EXPECT().SetReviewHold(mock.Anything, r.task.ID, mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Once()
			}
			hold, err := r.start(tc.in)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				assert.Contains(t, err.Error(), tc.text)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, startSHA, hold.SHA)
		})
	}
}

// A back that the task changed after is named in the refusal with the way to read it again.
func TestStartReview_RefusalSaysThatTheTaskChanged(t *testing.T) {
	r := newStartRig(t)
	r.says(said(model.ReviewBack, startSHA, "codex", time.Hour))
	_, err := r.start(task.ReviewStartInput{SpecChanged: func(context.Context, *model.Comment) (string, error) { return "Q1 was answered", nil }})
	require.ErrorIs(t, err, task.ErrAlreadyReviewed)
	assert.Contains(t, err.Error(), "the task changed after it: Q1 was answered")
}

// The commit of the last verdict is a second write: when it is missing it is made first,
// and the start is stored only while the record is the one that was read.
func TestStartReview_NamesTheCommitOfTheLastVerdict(t *testing.T) {
	r := newStartRig(t)
	last := said(model.ReviewOK, "", "codex", time.Minute)
	r.task.VerdictCommit = &model.VerdictCommit{ReviewID: bson.NewObjectID(), CommentID: last.ID, SHA: startSHA}
	r.says(last)
	r.verdicts.EXPECT().SetReviewSHA(mock.Anything, last.ID, startSHA).Return(nil).Once()
	_, err := r.start(task.ReviewStartInput{})
	require.ErrorIs(t, err, task.ErrAlreadyReviewed)

	last.Review.SHA = ""
	r.verdicts.EXPECT().SetReviewSHA(mock.Anything, last.ID, startSHA).Return(nil).Once()
	r.storage.EXPECT().SetReviewHold(mock.Anything, r.task.ID, mock.Anything, r.task.VerdictCommit, mock.Anything).Return(true, nil).Once()
	_, err = r.start(task.ReviewStartInput{Again: "the day is over"})
	require.NoError(t, err, "again names it too, whatever the verdicts say")

	other := strings.Repeat("d", 40)
	r.storage.EXPECT().SetReviewHold(mock.Anything, r.task.ID, mock.Anything, r.task.VerdictCommit, mock.Anything).Return(false, nil).Once()
	_, err = r.start(task.ReviewStartInput{SHA: other})
	require.ErrorIs(t, err, task.ErrHandoffChanged, "a verdict ended a review between the read and the write")
}

// One review per task, also a closed one; a refused start names the reader.
func TestStartReview_OneAtATime(t *testing.T) {
	r := newStartRig(t)
	now := utc.Now()
	r.task.ReviewHold = &model.ReviewHold{ID: bson.NewObjectID(), Reviewer: "Codex", SHA: startSHA, StartedAt: now, ExpiresAt: now.Add(time.Hour)}
	_, err := r.start(task.ReviewStartInput{})
	require.ErrorIs(t, err, task.ErrReviewInProgress)
	assert.Contains(t, err.Error(), "Codex reads a1b2c3d4")

	_, err = r.start(task.ReviewStartInput{SHA: startSHA[:8]})
	require.ErrorIs(t, err, task.ErrHandoffSHA)
	_, err = newStartRig(t).start(task.ReviewStartInput{Again: strings.Repeat("x", model.MaxHandoffNote+1)})
	require.ErrorIs(t, err, task.ErrReviewReason)

	closed := newStartRig(t)
	closed.task.Status = model.StatusDone
	closed.says()
	var stored *model.ReviewHold
	closed.storage.EXPECT().SetReviewHold(mock.Anything, closed.task.ID, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ bson.ObjectID, h *model.ReviewHold, _ *model.VerdictCommit, _ time.Time) (bool, error) {
			stored = h
			return true, nil
		}).Once()
	_, err = closed.start(task.ReviewStartInput{CommitOnly: true})
	require.NoError(t, err)
	assert.True(t, stored.CommitOnly)
}

// Only the verdict that ends the review hands its commit to the record; a review that is
// not the current one is refused.
func TestFinishReview_TheVerdictTakesTheCommit(t *testing.T) {
	r := newStartRig(t)
	id, verdict := bson.NewObjectID(), bson.NewObjectID()
	r.task.ReviewHold = &model.ReviewHold{ID: id, SHA: startSHA}
	r.storage.EXPECT().ClearReviewHold(mock.Anything, r.task.ID, id, &model.VerdictCommit{ReviewID: id, CommentID: verdict, SHA: startSHA}).Return(true, nil).Once()
	require.NoError(t, r.s.AnswerReview(r.ctx, r.task.ID.Hex(), id.Hex(), verdict))
	r.storage.EXPECT().ClearReviewHold(mock.Anything, r.task.ID, id, (*model.VerdictCommit)(nil)).Return(false, nil).Once()
	require.ErrorIs(t, r.s.EndReview(r.ctx, r.task.ID.Hex(), id.Hex()), task.ErrReviewNotCurrent, "another one was first")
	require.ErrorIs(t, r.s.EndReview(r.ctx, r.task.ID.Hex(), bson.NewObjectID().Hex()), task.ErrReviewNotCurrent)
}
