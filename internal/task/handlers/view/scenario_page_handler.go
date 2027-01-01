package view

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/utc"
)

// page serves GET /t/:key/scenarios, the Scenarios page of a task
// (HERO-239): a full page, so a plain link (or a boosted one) lands here.
// ?s= selects the scenario shown in the sheet (an unknown id falls back to
// the first) and ?tab= the sheet tab. Like /t/:key, a key outside the
// caller's tenant or token areas is simply not found.
func (h *ScenarioHandler) page(c fiber.Ctx) error {
	key := c.Params("key")
	if !taskkey.Valid(key) {
		return task.ErrTaskNotFound
	}
	t, err := h.tasks.GetByKey(c.Context(), key)
	if err != nil {
		return err
	}
	return renderTempl(c, views.ScenarioPage(h.pageData(c, t, c.Query("tab"))))
}

// pageData is the page of t with the pull request heads that a verdict on a @ci scenario is
// about. Without them the page still opens and says so, and such a verdict is refused;
// PullHeads has logged why.
func (h *ScenarioHandler) pageData(c fiber.Ctx, t *model.Task, tab string) views.ScenarioPageData {
	d := views.NewScenarioPageData(t, c.Query("s"), tab, utc.Now())
	d.NameHistory(readerOf(c.Context(), h.names, h.log, d.ScenarioPeople()))
	if !d.Judge || !slices.ContainsFunc(t.Scenarios, func(sc model.Scenario) bool { return sc.Tag == "ci" }) {
		return d
	}
	heads, err := h.editor.PullHeads(c.Context(), t)
	if err != nil {
		d.Revs.Heads = model.HeadsUnknown
		return d
	}
	d.Revs.Heads = model.HeadsText(heads)
	return d
}

// respond answers an action on a scenario. The task page panel and the
// Scenarios page post to the same routes; the page marks its requests with
// ?page=1 (and ?s= for the selection), and gets its own body back so the
// user stays on the page. runResult is read to screen readers after a run.
func (h *ScenarioHandler) respond(c fiber.Ctx, t *model.Task, runResult string) error {
	if c.Query("page") == "1" {
		d := h.pageData(c, t, "")
		d.RunResult = runResult
		return renderTempl(c, views.ScenarioSplit(d))
	}
	return h.panel(c, t, runResult)
}
