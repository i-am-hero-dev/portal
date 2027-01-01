package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// rrSessions are what the hooks reported: a Codex session that names nothing, one that
// names itself in its calls, and one of an older plugin, which sends no start time.
func (r *rrRig) rrSessions() {
	rows := []eventmodel.SessionRow{
		{Session: eventmodel.Session{SessionID: "codex-0199-ab"}},
		{Session: eventmodel.Session{SessionID: "s-named", MCPCallers: []string{"tok#7-100-5"}}},
	}
	list := eventmocks.NewSessionList(r.t)
	for i := range rows {
		list.EXPECT().GetSession(mock.Anything, rows[i].SessionID).Return(&rows[i], nil).Maybe()
	}
	list.EXPECT().GetSession(mock.Anything, mock.Anything).Return(nil, agentevent.ErrSessionNotFound).Maybe()
	list.EXPECT().ListSessions(mock.Anything).Return(rows, nil).Maybe()
	r.cfg.Sessions, r.cfg.SessionMessages = list, mcpmocks.NewSessionMessenger(r.t)
}

// An id that does not say who calls is no name: the ok is kept, does not count, and the
// reviewer reads what to do.
func TestReviewTask_WhoTheReviewerIs(t *testing.T) {
	for name, tc := range map[string]struct {
		caller, session string
		note            string // "" = the ok counts
	}{
		"a Codex session by its id":     {caller: "cdx", session: "0199-ab"},
		"no id":                         {caller: "cdx", note: "$CODEX_THREAD_ID"},
		"an id nobody reported":         {caller: "cdx", session: "0199-zz", note: "does not know session 0199-zz"},
		"the id of one that names":      {caller: "cdx", session: "s-named", note: "names itself in its calls"},
		"an older plugin, nobody known": {caller: "tok#7-999", note: "plugin is too old"},
		"an older plugin of one hook":   {caller: "tok#7-100"},
		"a client that names itself":    {caller: "tok#8-1-1"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.rrSessions()
			r.caller.ID = tc.caller
			r.stores()
			out := r.serve().must("review_task", rrVerdict("ok", map[string]any{"session_id": tc.session}))
			require.Len(t, r.stored, 1)
			assert.Equal(t, tc.note != "", r.stored[0].ReviewerUnknown, out)
			if tc.note != "" {
				assert.Contains(t, out, "does not count for release_candidate")
				assert.Contains(t, out, tc.note)
				return
			}
			assert.NotContains(t, out, "does not count")
		})
	}
}

// Its own word cannot make a client that names itself another session: the author stays
// the author with any session_id.
func TestReviewTask_ANamedClientCannotBeAnother(t *testing.T) {
	r := newRoundRig(t)
	r.rrSessions()
	r.said = []*taskmodel.Comment{rrReport(rrCaller, rrSHA)}
	assert.Contains(t, r.serve().refused("review_task", rrVerdict("ok", map[string]any{"session_id": "codex-0199-ab"})), "your session worked on WORK-1")
	assert.Empty(t, r.stored)
}
