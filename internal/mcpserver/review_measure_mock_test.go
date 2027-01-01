package mcpserver_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Only measure_only narrows a review: a brief alone comes on top of the whole one,
// whatever it says.
func TestStartReview_OnlyMeasureOnlyNarrowsIt(t *testing.T) {
	for name, more := range map[string]map[string]any{
		"a brief":       {"brief": "the code has its ok: read only S3"},
		"a measurement": {"brief": "read S3", "again": true, "reason": "the day is over", "measure_only": true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			ok := rrBack(rrSHA, "x")
			ok.Review = &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: rrSHA}
			r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in *task.ReviewStartInput) bool { return in.Again == "" })).Return(ok, nil).Maybe()
			h := mcpmocks.NewHostedReviews(t)
			h.EXPECT().Ready(mock.Anything, mock.Anything, rrSHA).Return(nil).Maybe()
			var started []*runner.CommitReviewStart
			h.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(rrStarted(&started)).Once()
			var in *task.ReviewStartInput
			r.starts(&in)
			r.serve(r.hosted(h)).must("start_review", rrStart(rrSHA, "Codex", more))
			require.Len(t, started, 1)
			assert.Equal(t, more["measure_only"] == true, started[0].Measure)
			assert.Equal(t, more["brief"], started[0].Brief)
			assert.Equal(t, rrSHA, started[0].SHA)
		})
	}
}

// The reviewer of a measurement looks for no findings, so its verdict must never be the
// first one on the code: without an ok that counts nothing starts.
func TestStartReview_MeasureOnlyNeedsAnOk(t *testing.T) {
	verdict := func(r *taskmodel.Review) *taskmodel.Comment { r.SHA = rrSHA; return &taskmodel.Comment{Review: r} }
	all := map[string]any{"brief": "read S3", "again": true, "reason": "the day is over", "measure_only": true}
	for name, c := range map[string]struct {
		last  *taskmodel.Comment
		leave []string
		want  string
	}{
		"no verdict":            {nil, nil, "has none"},
		"a back":                {verdict(&taskmodel.Review{Verdict: taskmodel.ReviewBack}), nil, "has none"},
		"an ok of nobody known": {verdict(&taskmodel.Review{Verdict: taskmodel.ReviewOK, ReviewerUnknown: true}), nil, "has none"},
		"no brief":              {nil, []string{"brief"}, "goes with again"},
		"not once more":         {nil, []string{"again", "reason"}, "goes with again"},
		"an ok beside a back":   {verdict(&taskmodel.Review{Verdict: taskmodel.ReviewOK}), nil, "still stands"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(c.last, nil).Maybe()
			if c.want == "still stands" {
				r.said = []*taskmodel.Comment{rrBack(rrSHA, "two at once"), {AuthorID: "reviewer", CreatedAt: utc.Now(), Review: c.last.Review}}
			}
			args := map[string]any{}
			for k, v := range all {
				args[k] = v
			}
			for _, k := range c.leave {
				delete(args, k)
			}
			h := mcpmocks.NewHostedReviews(t)
			h.EXPECT().Ready(mock.Anything, mock.Anything, rrSHA).Return(nil).Maybe()
			assert.Contains(t, r.serve(r.hosted(h)).refused("start_review", rrStart(rrSHA, "Codex", args)), c.want)
		})
	}
}

func TestStartReview_AnOpenSessionIsToldTheScope(t *testing.T) {
	for measure, want := range map[bool]string{true: "do only what is asked here", false: "on top of the whole review"} {
		t.Run(want, func(t *testing.T) {
			r := newRoundRig(t)
			queue := r.openSessions()
			ok := &taskmodel.Comment{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: rrSHA}}
			r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(ok, nil)
			var in *task.ReviewStartInput
			r.starts(&in)
			queue.EXPECT().SendAs(mock.Anything, mock.Anything, "s-reader", "", mock.MatchedBy(func(text string) bool { return strings.Contains(text, want) })).
				RunAndReturn(func(_ context.Context, id bson.ObjectID, to, _, _ string) (*agentmsg.Message, error) {
					return &agentmsg.Message{ID: id, SessionID: to}, nil
				}).Once()
			args := map[string]any{"session_id": "s-reader", "again": true, "reason": "the day is over", "brief": "read S3", "measure_only": measure}
			r.serve().must("start_review", rrStart(rrSHA, "Opus", args))
		})
	}
}
