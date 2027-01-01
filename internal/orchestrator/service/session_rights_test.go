package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

func rightsOpen() []orchestrator.Session {
	return []orchestrator.Session{
		{ID: "s1"},
		{ID: "pm", NoWork: true, NoReview: true, KeyRole: "Project manager"},
		{ID: "lead", NoWork: true, KeyRole: "Technical lead"},
		{ID: "new", NoWork: true, NoReview: true, KeyUnknown: true},
	}
}

func TestSave_DropsAChoiceTheKeyCannotDo(t *testing.T) {
	w := newWorld(t)
	w.open = rightsOpen()
	in := worldInput()
	in.Sessions, in.Reviewers = []string{"s1", "lead", "pm"}, []string{}
	w.save(in)
	assert.Equal(t, []string{"s1"}, w.saved().set.Sessions)
}

func TestSave_KeepsAnUnknownKey(t *testing.T) {
	w := newWorld(t)
	w.open = rightsOpen()
	in := worldInput()
	in.Sessions, in.Reviewers = []string{"new"}, []string{"lead", "pm"}
	w.save(in)
	assert.Equal(t, []string{"new"}, w.saved().set.Sessions)
	assert.Equal(t, []string{"lead"}, w.saved().set.Reviewers)
}

func TestReviewSessions_FallsBackFromAnIneligibleChoice(t *testing.T) {
	w := newWorld(t)
	w.open = rightsOpen()
	w.on()
	w.set.Reviewers = []string{"pm"}
	got, err := w.svc.ReviewSessions(w.ctx, w.project)
	require.NoError(t, err)
	assert.Equal(t, []string{"s1"}, got)
}

// A manager named by update_orchestrator is stored for neither use, also when it
// already is the only stored reviewer, and the sessions for tasks review instead.
func TestManage_NeverStoresAChoiceTheKeyForbids(t *testing.T) {
	for name, c := range map[string]struct {
		reviewers []string
		use       string
	}{
		"for tasks":                      {nil, model.UseTasks},
		"for reviews":                    {nil, model.UseReviews},
		"stored as sole reviewer, again": {[]string{"pm"}, model.UseReviews},
		"stored as sole reviewer, moved": {[]string{"pm"}, model.UseTasks},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.open = rightsOpen()
			w.on()
			w.set.Reviewers = c.reviewers
			_, err := w.svc.Manage(managing(), w.project, &orchestrator.Patch{Uses: []orchestrator.SessionUse{{ID: "pm", Use: c.use}}})
			require.NoError(t, err)
			if len(w.wrote.saves) > 0 {
				w.set = w.saved().set
			}
			assert.Equal(t, []string{"s1"}, w.set.Sessions)
			assert.Empty(t, w.set.Reviewers)
			got, err := w.svc.ReviewSessions(w.ctx, w.project)
			require.NoError(t, err)
			assert.Equal(t, []string{"s1"}, got)
		})
	}
}
