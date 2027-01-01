package wire

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/wire/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

const mergeNote = "f1 has an ok, and 1a2b3c4d merges the default branch into it."

func noteOf(note string, err error) func(context.Context, *taskmodel.Task, string, string) (string, error) {
	return func(context.Context, *taskmodel.Task, string, string) (string, error) { return note, err }
}

func TestHostedFirst_TheNoteOfAMerge(t *testing.T) {
	for name, tc := range map[string]struct {
		note string
		err  error
		want string
	}{
		"a merge of main":       {note: mergeNote, want: mergeNote},
		"any other commit":      {},
		"the note was not made": {err: errors.New("GitHub is down")},
	} {
		t.Run(name, func(t *testing.T) {
			f := &hostedFake{}
			h := &HostedFirst{Hosted: f, Tasks: f, Open: f, Note: noteOf(tc.note, tc.err)}
			_, err := h.Ask(t.Context(), &reaction.Record{ForRelease: true}, &reaction.Attempt{Session: runnermodel.CommitReviewer(bson.NewObjectID())}, "")
			require.NoError(t, err)
			assert.Nil(t, f.in.Note, "a review for the release")
			_, err = h.Ask(t.Context(), &reaction.Record{}, &reaction.Attempt{Session: runnermodel.CommitReviewer(bson.NewObjectID())}, "")

			require.NoError(t, err)
			require.NotNil(t, f.in.Note)
			assert.Equal(t, tc.want, f.in.Note(t.Context()))
		})
	}
}

// An open session reads it before the request, which is kept before it is sent. A security
// review and an attempt asked before requests were kept are sent the plain request.
func TestHostedFirst_TheNoteOfAnOpenSession(t *testing.T) {
	for name, tc := range map[string]struct {
		review string
		old    bool
		err    error
		want   string
	}{
		"codex":            {review: tasktier.ReviewCodex, want: mergeNote + "\n\nplease review"},
		"security":         {review: tasktier.ReviewSecurity, want: "please review"},
		"an older attempt": {review: tasktier.ReviewCodex, old: true, want: "please review"},
		"GitHub is silent": {review: tasktier.ReviewCodex, err: errors.New("down"), want: "please review"},
	} {
		t.Run(name, func(t *testing.T) {
			f, kept := &hostedFake{}, mocks.NewRequests(t)
			h := &HostedFirst{Hosted: f, Tasks: f, Open: f, Note: noteOf(mergeNote, tc.err), Requests: kept}
			a := &reaction.Attempt{RunID: bson.NewObjectID(), Session: "codex-open", KeepsRequest: !tc.old}
			if !tc.old && tc.review == tasktier.ReviewCodex {
				kept.EXPECT().KeepRequest(mock.Anything, mock.Anything, a.RunID, tc.want).Return(tc.want, nil).Once()
			}

			_, err := h.Ask(t.Context(), &reaction.Record{Review: tc.review}, a, "please review")

			require.NoError(t, err)
			assert.Equal(t, tc.want, f.text)
		})
	}
}

// A kept request is sent again as it is: nothing is looked up, so neither a changed
// approval nor a silent GitHub changes the text or stops the check of a sent message.
func TestHostedFirst_TheRequestOfAnAttemptStaysItsText(t *testing.T) {
	f := &hostedFake{}
	h := &HostedFirst{Hosted: f, Tasks: f, Open: f, Requests: mocks.NewRequests(t),
		Note: func(context.Context, *taskmodel.Task, string, string) (string, error) {
			t.Fatal("the merge is looked up again")
			return "", nil
		}}

	_, err := h.Ask(t.Context(), &reaction.Record{}, &reaction.Attempt{Session: "codex-open", KeepsRequest: true, Request: "as first sent"}, "please review")

	require.NoError(t, err)
	assert.Equal(t, "as first sent", f.text)
}

func TestHostedFirst_NothingIsSentWithoutAKeptRequest(t *testing.T) {
	down, f, kept := errors.New("MongoDB is down"), &hostedFake{}, mocks.NewRequests(t)
	kept.EXPECT().KeepRequest(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return("", down).Once()
	h := &HostedFirst{Hosted: f, Tasks: f, Open: f, Note: noteOf(mergeNote, nil), Requests: kept}

	_, err := h.Ask(t.Context(), &reaction.Record{}, &reaction.Attempt{Session: "codex-open", KeepsRequest: true}, "please review")

	assert.ErrorIs(t, err, down)
	assert.Empty(t, f.text)
}

// The lookup has its own limit, so what is left of the look keeps and sends the request.
func TestHostedFirst_TheLookupOfANoteHasALimit(t *testing.T) {
	f, kept := &hostedFake{}, mocks.NewRequests(t)
	var lookup, store bool
	kept.EXPECT().KeepRequest(mock.Anything, mock.Anything, mock.Anything, "please review").
		Run(func(ctx context.Context, _, _ bson.ObjectID, _ string) { _, store = ctx.Deadline() }).Return("please review", nil).Once()
	h := &HostedFirst{Hosted: f, Tasks: f, Open: f, Requests: kept, Note: func(ctx context.Context, _ *taskmodel.Task, _, _ string) (string, error) {
		_, lookup = ctx.Deadline()
		return "", context.DeadlineExceeded
	}}

	_, err := h.Ask(context.Background(), &reaction.Record{}, &reaction.Attempt{Session: "codex-open", KeepsRequest: true}, "please review")

	require.NoError(t, err)
	assert.True(t, lookup)
	assert.False(t, store)
	assert.Equal(t, "please review", f.text)
}
