package wire

import (
	"cmp"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/reaction/wire/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

func TestHostedFirst_AnEndedAttemptGetsNoRequest(t *testing.T) {
	f, kept := &hostedFake{}, mocks.NewRequests(t)
	kept.EXPECT().KeepRequest(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return("", reaction.ErrNotWaiting).Once()
	h := &HostedFirst{Hosted: f, Tasks: f, Open: f, Note: noteOf(mergeNote, nil), Requests: kept}

	why, err := h.Ask(t.Context(), &reaction.Record{}, &reaction.Attempt{Session: "codex-open", KeepsRequest: true}, "please review")

	require.NoError(t, err)
	assert.Equal(t, "the review is not waited for any more", why)
	assert.Empty(t, f.text)
}

// inbox is the queue of one session: a message id is queued once, and its text stays.
type inbox struct {
	queue
	sent map[bson.ObjectID][]string
}

func (i *inbox) SendToSessionOnce(_ context.Context, id bson.ObjectID, _, text, _ string) (*agentmsg.Message, error) {
	i.sent[id] = append(i.sent[id], text)
	return i.m, nil
}

// Two senders make other texts, one without the note as GitHub is down, and the next look
// has the stored one: the session is sent one text under one id, and its receipt is read.
func TestHostedFirst_OneTextForAllSends(t *testing.T) {
	const won = mergeNote + "\n\nplease review"
	open, kept, stored := row("codex-open", bson.NewObjectID(), 0), mocks.NewRequests(t), ""
	kept.EXPECT().KeepRequest(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _, _ bson.ObjectID, text string) (string, error) {
			stored = cmp.Or(stored, text)
			return stored, nil
		}).Twice()
	q := &inbox{queue: queue{m: &agentmsg.Message{CreatedAt: noon}, s: &open}, sent: map[bson.ObjectID][]string{}}
	f := &hostedFake{}
	h := &HostedFirst{Hosted: f, Tasks: f, Open: &CodexSessions{List: q, Messages: q, Now: func() time.Time { return noon }}, Requests: kept}
	a := &reaction.Attempt{RunID: bson.NewObjectID(), Session: "codex-open", KeepsRequest: true}

	for _, note := range []func(context.Context, *taskmodel.Task, string, string) (string, error){noteOf(mergeNote, nil), noteOf("", context.DeadlineExceeded)} {
		h.Note = note
		why, err := h.Ask(t.Context(), &reaction.Record{}, a, "please review")
		require.NoError(t, err)
		assert.Empty(t, why)
	}
	a.Request = stored
	why, err := h.Ask(t.Context(), &reaction.Record{}, a, "please review")

	require.NoError(t, err)
	assert.Empty(t, why)
	assert.Equal(t, map[bson.ObjectID][]string{a.RunID: {won, won, won}}, q.sent)
}

func TestHostedFirst_AReleaseReviewHasNoNote(t *testing.T) {
	f := &hostedFake{}
	h := &HostedFirst{Hosted: f, Tasks: f, Open: f, Requests: mocks.NewRequests(t),
		Note: func(context.Context, *taskmodel.Task, string, string) (string, error) { return mergeNote, nil }}

	_, err := h.Ask(t.Context(), &reaction.Record{Review: tasktier.ReviewCodex, ForRelease: true},
		&reaction.Attempt{Session: "codex-open", KeepsRequest: true}, "please review")

	require.NoError(t, err)
	assert.Equal(t, "please review", f.text)
}
