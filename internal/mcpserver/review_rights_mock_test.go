package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
)

// A review is held only for a session that has reported: nobody else would answer it.
func TestCheckAway_AReview(t *testing.T) {
	r := newRoundRig(t)
	r.openSessions()
	r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(nil, nil).Maybe()
	got := r.serve().refused("start_review", rrStart(rrSHA, "Opus", map[string]any{"session_id": "s-nobody"}))
	assert.Contains(t, got, "no session s-nobody has reported")
}

// A key that may give no verdict gets no review, and no reading of a text.
func TestCheckAway_AKeyWithoutVerdicts(t *testing.T) {
	for name, row := range map[string]eventmodel.SessionRow{
		"executor":        {NoReview: true, KeyRole: "Executor"},
		"project manager": {NoWork: true, NoReview: true, KeyRole: "Project manager"},
		"unknown key":     {NoWork: true, NoReview: true, KeyUnknown: true},
	} {
		t.Run(name, func(t *testing.T) { refusesReview(t, row) })
	}
}

func refusesReview(t *testing.T, row eventmodel.SessionRow) {
	r := newRoundRig(t)
	row.SessionID = "s-other"
	list := eventmocks.NewSessionList(t)
	list.EXPECT().GetSession(mock.Anything, "s-other").Return(&row, nil)
	r.cfg.Sessions = list
	r.handoffs.EXPECT().RefusingVerdict(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(nil, nil).Maybe()
	got := r.serve().refused("start_review", rrStart(rrSHA, "Opus", map[string]any{"session_id": "s-other"}))
	assert.Contains(t, got, "may not be given this")
}
