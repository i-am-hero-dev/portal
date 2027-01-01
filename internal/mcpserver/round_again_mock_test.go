package mcpserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// openSessions puts a message queue behind the tools; only s-reader has reported.
func (r *rrRig) openSessions() *mcpmocks.SessionMessenger {
	list, queue := eventmocks.NewSessionList(r.t), mcpmocks.NewSessionMessenger(r.t)
	now := utc.Now()
	list.EXPECT().GetSession(mock.Anything, "s-reader").Return(&eventmodel.SessionRow{Session: eventmodel.Session{SessionID: "s-reader", LastEventAt: now, ChannelSeenAt: &now},
		ProjectsKnown: true, Projects: []eventmodel.ProjectRef{{ID: r.work.ProjectID}}}, nil).Maybe()
	list.EXPECT().GetSession(mock.Anything, mock.Anything).Return(nil, agentevent.ErrSessionNotFound).Maybe()
	list.EXPECT().ListSessions(mock.Anything).Return(nil, nil).Maybe()
	r.cfg.Sessions, r.cfg.SessionMessages = list, queue
	return queue
}

// One more review of a commit needs a reason and something to read: without them nothing starts.
func TestStartReview_AgainNeedsAReasonAndABrief(t *testing.T) {
	r := newRoundRig(t)
	r.openSessions()
	r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(nil, nil).Maybe()
	r.serve()
	again := func(more map[string]any) map[string]any {
		return rrStart(rrSHA, "Opus", more)
	}
	for want, more := range map[string]map[string]any{
		"go together":                          {"again": true, "brief": "measure S3"},
		"go together: ":                        {"reason": "the day is over", "brief": "measure S3"},
		"needs a brief":                        {"again": true, "reason": "the day is over", "brief": " ", "session_id": "s-reader"},
		"brief is over":                        {"again": true, "reason": "the day is over", "brief": strings.Repeat("x", 4001), "session_id": "s-reader"},
		"3400":                                 {"again": true, "reason": "the day is over", "brief": strings.Repeat("x", 3401), "session_id": "s-reader"},
		"a reviewer that gets the brief":       {"again": true, "reason": "the day is over", "brief": "measure S3"},
		"a brief reaches only a hosted review": {"brief": "measure S3"},
	} {
		assert.Contains(t, r.refused("start_review", again(more)), strings.TrimSuffix(want, ": "), want)
	}
}

// An open session gets the brief from iamhero, and without the message no review stays.
func TestStartReview_AgainTellsTheOpenSession(t *testing.T) {
	r := newRoundRig(t)
	queue := r.openSessions()
	r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(nil, nil)
	args := rrStart(rrSHA, "Opus", map[string]any{"session_id": "s-reader", "again": true, "reason": " the day is over ", "brief": "measure S3 from 09:50 to 10:50 UTC"})

	var in *task.ReviewStartInput
	r.starts(&in)
	queue.EXPECT().SendAs(mock.Anything, mock.Anything, "s-reader", "", mock.Anything).Return(nil, errors.New("the queue is down")).Once()
	r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(id string) bool { return id == in.ID.Hex() })).Return(nil).Once()
	r.serve()
	assert.Contains(t, r.refused("start_review", args), "queue is down")

	r.starts(&in)
	var told string
	queue.EXPECT().SendAs(mock.Anything, mock.Anything, "s-reader", "", mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, to, _, text string) (*agentmsg.Message, error) {
		told = text
		return &agentmsg.Message{ID: id, SessionID: to}, nil
	}).Once()
	out := r.must("start_review", args)
	assert.Contains(t, out, "send no message")
	assert.Contains(t, out, `"again_reason":"the day is over"`)
	assert.Equal(t, "the day is over", in.Again)
	for _, part := range []string{"WORK-1", rrSHA[:8], "the day is over", "measure S3 from 09:50 to 10:50 UTC", "review_id "} {
		assert.Contains(t, told, part)
	}
}

// After a back and a later answer iamhero writes what changed, for the reviewer and in the
// refusal; a brief of the caller goes first and must leave room for it.
func TestStartReview_TheSpecChangedAfterTheBack(t *testing.T) {
	r := newRoundRig(t)
	queue := r.openSessions()
	back := rrBack(rrSHA, "the empty name is accepted")
	r.said = []*taskmodel.Comment{back}
	later := back.CreatedAt.Add(1e9)
	r.work.Questions = []taskmodel.Question{{ID: "Q3", Text: "Is the empty name a point of this task?", Answer: "No, DEMO-2 measures it", AnsweredAt: &later}}
	r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in *task.ReviewStartInput) bool { return in.Again == "" })).Return(back, nil)
	r.tasks.Service.EXPECT().DescriptionHistory(mock.Anything, r.work.ID.Hex()).Return(nil, nil)
	var in *task.ReviewStartInput
	r.starts(&in)
	var told string
	queue.EXPECT().SendAs(mock.Anything, mock.Anything, "s-reader", "", mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, to, _, text string) (*agentmsg.Message, error) {
		told = text
		return &agentmsg.Message{ID: id, SessionID: to}, nil
	}).Once()
	r.serve()
	again := func(brief string) map[string]any {
		return rrStart(rrSHA, "Opus", map[string]any{"session_id": "s-reader", "again": true, "reason": "the spec changed after the back", "brief": brief})
	}
	assert.Contains(t, r.refused("start_review", again(strings.Repeat("x", 2199))), "no room for what changed")

	r.must("start_review", again("Look at the title too."))
	assert.Equal(t, back.ID, in.After, "the review is about this back")
	for _, part := range []string{"Look at the title too.\n\n", "[blocker] the empty name is accepted", "No, DEMO-2 measures it", "Is the empty name a point of this task?"} {
		assert.Contains(t, told, part)
	}
	names, err := in.SpecChanged(t.Context(), back)
	require.NoError(t, err)
	assert.Equal(t, "Q3 was answered", names)
}

// A verdict that is no back, and a back that nothing changed after, give iamhero nothing to write.
func TestStartReview_NothingChangedSinceTheVerdict(t *testing.T) {
	ok, back := rrBack(rrSHA, "x"), rrBack(rrSHA, "x")
	ok.Review.Verdict = taskmodel.ReviewOK
	for name, last := range map[string]*taskmodel.Comment{"an ok": ok, "a back, unchanged": back} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.said = []*taskmodel.Comment{last}
			r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(last, nil)
			r.tasks.Service.EXPECT().DescriptionHistory(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Maybe()
			args := rrStart(rrSHA, "Opus", map[string]any{"session_id": "s-reader", "again": true, "reason": "once more"})
			assert.Contains(t, r.serve().refused("start_review", args), "needs a brief")
		})
	}
}
