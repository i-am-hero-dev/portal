package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator/handout"
	handoutmocks "iamhero.dev/internal/orchestrator/handout/mocks"
	"iamhero.dev/internal/orchestrator/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
)

// someEnded are sessions of the project, by whether they ended.
type someEnded struct {
	project bson.ObjectID
	closed  map[string]bool
	fails   []string // the sessions that cannot be read
	noRules bool     // the projects of the sessions are not known
}

func (e *someEnded) session(_ context.Context, id string) (*eventmodel.SessionRow, error) {
	closed, known := e.closed[id]
	if slices.Contains(e.fails, id) {
		return nil, errors.New("no answer")
	} else if !known {
		return nil, agentevent.ErrSessionNotFound
	}
	return &eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id, Closed: closed}, ProjectsKnown: !e.noRules, Projects: []eventmodel.ProjectRef{{ID: e.project}}}, nil
}

// limitWaits: s2 waits for its usage limit. It is open, so a task can be queued for it.
func limitWaits(context.Context) ([]*runnermodel.Run, error) {
	return []*runnermodel.Run{{SessionID: "s2"}}, nil
}

func TestStartOwn_NamesNoEndedSession(t *testing.T) {
	const unknown = "not known, the read failed: use none now."
	for name, tc := range map[string]struct {
		closed         map[string]bool
		fails          []string
		noRules        bool
		tasks, reviews string
	}{
		"one of each ended": {map[string]bool{"s1": true, "s2": false, "s3": false, "codex-1": true, "codex-2": false}, nil, false, "s2, s3.", "codex-2."},
		"all ended": {
			map[string]bool{"s1": true, "s2": true, "codex-1": true}, nil, false, "none: start a run for each task.",
			"none, the chosen ones ended. start_review still refuses a session for tasks.",
		},
		"one ended, a later one cannot be read": {
			map[string]bool{"s1": true, "s2": false, "codex-1": false, "codex-2": true}, []string{"s3"}, false,
			"s2. Others could not be read: do not use them.", "codex-1.",
		},
		"a reviewer cannot be read": {
			map[string]bool{"s1": true, "s2": false, "s3": false, "codex-1": true}, []string{"codex-2"}, false, "s2, s3.", unknown,
		},
		"none can be read":                      {nil, []string{"s1", "s2", "s3", "codex-1", "codex-2"}, false, unknown, unknown},
		"all ended, their projects not known":   {map[string]bool{"s1": true, "s2": true, "s3": true, "codex-1": true, "codex-2": true}, nil, true, "none: start a run for each task.", "none, the chosen ones ended. start_review still refuses a session for tasks."},
		"open ones whose projects nobody knows": {map[string]bool{"s1": false, "codex-1": false}, nil, true, unknown, unknown},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			r := w.runners()
			where := &someEnded{project: w.project, closed: tc.closed, fails: tc.fails, noRules: tc.noRules}
			sessions, limits := handoutmocks.NewSessions(t), handoutmocks.NewLimits(t)
			sessions.EXPECT().GetSession(mock.Anything, mock.Anything).RunAndReturn(where.session).Maybe()
			limits.EXPECT().LimitWaits(mock.Anything).RunAndReturn(limitWaits).Maybe()
			hands := &handout.Hands{Sessions: sessions, Limits: limits}
			out := mocks.NewHandOuts(t)
			out.EXPECT().Open(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(hands.Open).Maybe()
			out.EXPECT().OpenReviewers(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(hands.OpenReviewers).Maybe()
			out.EXPECT().MayReview(mock.Anything, mock.Anything).RunAndReturn(hands.MayReview).Maybe()
			w.cfg.HandOuts = out
			w.build()
			w.on()
			w.set.Sessions, w.set.Reviewers = []string{"s1", "s2", "s3"}, []string{"codex-1", "codex-2"}
			_, err := w.svc.StartOwn(w.ctx, w.project, "the heartbeat")
			require.NoError(t, err)
			prompt := r.started[0].Prompt
			assert.Equal(t, tc.tasks, namesIn(t, prompt, "- Open sessions of the owner you may hand tasks to: "))
			assert.Equal(t, tc.reviews, namesIn(t, prompt, "- Open sessions of the owner that only review: "))
			assert.Empty(t, w.wrote.saves, "the settings are the owner's")
		})
	}
}
