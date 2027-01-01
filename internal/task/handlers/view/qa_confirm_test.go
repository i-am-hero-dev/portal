package view

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
)

// findings are more than the open-subtask message names, with one key in two rounds.
func findings() []model.QABlocker {
	out := []model.QABlocker{{Round: 1, Key: "DEMO-1/defect/<b>"}, {Round: 2, Key: "DEMO-1/defect/<b>"}}
	for i := range 5 {
		out = append(out, model.QABlocker{Round: 2, Key: "gap:" + strconv.Itoa(i)})
	}
	return out
}

func TestQAConfirm_BothFormsShowAndSendEveryFinding(t *testing.T) {
	for name, tc := range map[string]struct{ method, path, field, value string }{
		"direct close":  {http.MethodPost, "/close-direct", "why", "shipped by hand yesterday"},
		"status editor": {http.MethodPut, "/inline/status", "status", "done"},
	} {
		t.Run(name, func(t *testing.T) {
			c := &closing{cur: newCloseTask(), updErr: &task.QAFindingsError{Blockers: findings()}}
			c.cur.Status = "review"
			app := closeApp(t, c)
			path := "/tasks/" + c.cur.ID.Hex() + tc.path
			form := url.Values{tc.field: {tc.value}}

			status, marker, body := ask(t, app, tc.method, path, form)
			require.Equal(t, http.StatusConflict, status)
			assert.Equal(t, "1", marker, "handlers.js swaps the fragment in")
			assert.Contains(t, body, "Close over 7 findings")
			assert.Contains(t, body, `value="1:DEMO-1/defect/&lt;b&gt;"`)
			assert.Contains(t, body, `value="2:gap:4"`)
			assert.NotContains(t, body, `name="confirm" value="1"`, "findings confirm no open subtasks")
			assert.Empty(t, c.updates[0].QAConfirm)
			assert.Empty(t, c.bodies, "a refused close posts nothing")

			form["qa"] = []string{"1:DEMO-1/defect/<b>", "2:gap:4", "junk"}
			status, marker, body = ask(t, app, tc.method, path, form)
			require.Equal(t, http.StatusConflict, status, "an unseen finding refuses the retry")
			assert.Equal(t, "1", marker)
			assert.Equal(t, []model.QABlocker{{Round: 1, Key: "DEMO-1/defect/<b>"}, {Round: 2, Key: "gap:4"}}, c.updates[1].QAConfirm)
			assert.Contains(t, body, "The findings changed")
			assert.Contains(t, body, "Close over 7 findings", "the whole list again")
			assert.Contains(t, body, `value="2:gap:0"`, "also what was not sent back")
		})
	}
}

// ask is send that returns the marker of a form that handlers.js swaps in although it is a 409.
func ask(t *testing.T, app *fiber.App, method, path string, form url.Values) (status int, marker, body string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header.Get("X-Confirm-Form"), string(b)
}

// Open subtasks are asked about after the findings: the confirmation goes along.
func TestQAConfirm_GoesAlongToTheNextQuestion(t *testing.T) {
	for name, path := range map[string]string{"direct close": "/close-direct", "status editor": "/inline/status"} {
		t.Run(name, func(t *testing.T) {
			c := &closing{cur: newCloseTask(), updErr: &task.OpenSubtasksError{Keys: []string{"DEMO-2"}}}
			c.cur.Status = "review"
			app := closeApp(t, c)
			method, form := http.MethodPost, url.Values{"why": {"shipped by hand yesterday"}, "qa": {"2:lost-answer"}}
			if path == "/inline/status" {
				method, form = http.MethodPut, url.Values{"status": {"done"}, "qa": {"2:lost-answer"}}
			}
			_, _, body := send(t, app, method, "/tasks/"+c.cur.ID.Hex()+path, form)
			assert.Contains(t, body, "DEMO-2")
			assert.Contains(t, body, `value="2:lost-answer"`)
		})
	}
}

// From todo the retry is a direct close, so the explanation must stay editable; an open
// question refuses whatever is confirmed, so nothing is offered then.
func TestQAConfirm_TheStatusFormAsksWhatItNeeds(t *testing.T) {
	c := &closing{cur: newCloseTask(), updErr: &task.QAFindingsError{Blockers: findings()[:1]}}
	app := closeApp(t, c)
	path := "/tasks/" + c.cur.ID.Hex() + "/inline/status"
	form := url.Values{"status": {"done"}, "reason": {"done"}}

	_, _, body := send(t, app, http.MethodPut, path, form)
	assert.Contains(t, body, `name="reason" value="done" required`)
	assert.Contains(t, body, "Close over 1 finding<")

	form["qa"] = []string{"9:gone"}
	_, _, body = send(t, app, http.MethodPut, path, form)
	assert.Contains(t, body, "1 finding of QA rounds, 1 new")

	c.cur.Questions = []model.Question{{ID: "Q1", Text: "Is there a limit?"}}
	_, _, body = send(t, app, http.MethodPut, path, form)
	assert.Contains(t, body, "Answer the open question")
	assert.NotContains(t, body, "Close over 1 finding<")
}
