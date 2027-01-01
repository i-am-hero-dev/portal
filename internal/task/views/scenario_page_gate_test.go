package views

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

// A task out of review has no ACCEPT / REJECT on its cards; the page says
// why and names the status, so the controls do not look lost.
func TestScenarioPage_OutOfReviewSaysWhyNoVerdicts(t *testing.T) {
	tk, now := pageTask()
	tk.Status = model.StatusInProgress
	d := NewScenarioPageData(tk, "", "", now)
	html := renderSplit(t, &d)

	assert.Contains(t, html, `class="t-sp-gate"`)
	assert.Contains(t, html, "appear on each card when the task is in review · now: <b>in progress</b>")
	assert.Contains(t, html, `href="/tasks/`+tk.ID.Hex()+`"`, "the gate links to the task's reviews")
	assert.NotContains(t, html, "/verdict?", "no verdict form outside review")

	tk.Status = model.StatusReview
	d = NewScenarioPageData(tk, "", "", now)
	html = renderSplit(t, &d)
	assert.NotContains(t, html, `class="t-sp-gate"`, "in review the buttons are there, no gate line")
	assert.Contains(t, html, "/verdict?")
	assert.Contains(t, html, `name="revs" value="0.0.0"`, "what was never written is number 0")
}

// New answers must not take the place of those the owner is judging.
func TestScenarioPageSkip_HoldsForAVerdict(t *testing.T) {
	tk, now := pageTask()
	d := NewScenarioPageData(tk, "", "", now)
	html := renderSplit(t, &d)
	for _, held := range []string{".t-scen-vin:not(:placeholder-shown)", ".t-scen-judge.htmx-request", ".t-scen-judge .t-form-error", ".t-hold-dlg[open]"} {
		assert.Contains(t, html, held)
	}
}

// The agent lane says what its parts are, and evidence cut for the card
// opens in full under it, escaped.
func TestScenarioPage_AgentEvidenceOpensInFullAndIsLabelled(t *testing.T) {
	tk, now := pageTask()
	d := NewScenarioPageData(tk, "S1", "", now)
	html := renderSplit(t, &d)

	assert.Contains(t, html, "evidence: reasoning")
	assert.Contains(t, html, ">confidence</span>")
	assert.Contains(t, html, `<details class="t-sp-ev">`, "multi-line evidence is cut on the card, so it folds open")
	assert.Contains(t, html, "the handler checks the URL\n&lt;img src=x onerror=alert(1)&gt;</div>", "full text keeps its lines and is escaped")
	assert.NotContains(t, html, payload)
	assert.NotContains(t, html, `<span class="t-sp-t">—</span>`, "no dash that looks like a control")

	tk.LastAnswers[0].Evidence = "short"
	d = NewScenarioPageData(tk, "S1", "", now)
	assert.Equal(t, 0, strings.Count(renderSplit(t, &d), `class="t-sp-ev"`), "short evidence needs no fold")
}
