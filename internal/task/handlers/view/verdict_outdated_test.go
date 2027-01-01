package view_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

var shownRevs = regexp.MustCompile(`name="revs" value="([\d.]+)"`)

// The owner judges what their page shows. The form says which revisions that
// was, and the verdict is for exactly those: one of an older page changes
// nothing and says to reload.
func TestVerdict_OfAnOlderPage(t *testing.T) {
	d := newDesk(t)
	d.task.AnswersRev, d.task.ScenarioRev, d.task.ChecksRev = 3, 2, 1
	d.svc.EXPECT().GetByKey(mock.Anything, d.task.Key).Return(d.task, nil)
	code, html := ask(t, d.app, alice, "GET /t/"+d.task.Key+"/scenarios", "")
	require.Equal(t, 200, code)
	revs := shownRevs.FindStringSubmatch(html)
	require.NotNil(t, revs, "the form says what it shows")
	assert.Equal(t, d.task.ScenarioRevs().String(), revs[1])

	route := "POST /tasks/" + d.task.ID.Hex() + "/scenarios/S1/verdict"
	refused := func(body string) {
		code, text := ask(t, d.app, alice, route, body)
		assert.Equal(t, http.StatusConflict, code, body)
		assert.Contains(t, text, "reload", body)
		assert.Empty(t, d.done, body)
	}
	for _, body := range []string{
		form("verdict", model.VerdictAccepted),                     // a page from before any field
		form("answers_rev", "1", "verdict", model.VerdictAccepted), // and from before the revisions
		form("revs", "x", "verdict", model.VerdictAccepted),
	} {
		refused(body) // no service is asked
	}

	seen := model.ScenarioRevs{Answers: 2, Scenarios: 2, Checks: 1}
	d.editor.ExpectedCalls = nil
	d.editor.EXPECT().SetVerdict(mock.Anything, d.task.ID.Hex(), seen, "S1", mock.Anything, mock.Anything).Return(nil, task.ErrVerdictOutdated)
	for _, verdict := range []string{model.VerdictAccepted, model.VerdictRejected, ""} {
		refused(form("revs", seen.String(), "verdict", verdict))
	}
}
