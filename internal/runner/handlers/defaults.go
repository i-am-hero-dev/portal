package handlers

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/errx"
)

// SetRunDefaults enables the projects' run defaults (HERO-196).
func (h *Handler) SetRunDefaults(d *service.RunDefaults) { h.defaults = d }

// RunDefaults are the projects' run defaults, nil when not enabled; MCP
// get_project reads them.
func (h *Handler) RunDefaults() *service.RunDefaults { return h.defaults }

// SetGitHubAccounts gives the GitHub accounts the person may open to the other
// members of a shared tenant; the form asks only a person who has one.
func (h *Handler) SetGitHubAccounts(f func(ctx context.Context) ([]string, error)) {
	h.githubAccounts = f
}

// setDefaults saves a project's default mode, machine and repo and its
// auto-merge opt-in; an empty choice for all of them removes the row. The row
// says what agents may do, so only our own page may send it, as for approvals.
func (h *Handler) setDefaults(c fiber.Ctx) error {
	if h.defaults == nil {
		return errx.NotFound("run defaults are not enabled")
	}
	if err := h.ownPageOnly(c); err != nil {
		return err
	}
	if drawn := c.FormValue("drawn"); drawn != "" && drawn != c.FormValue("project") {
		return errx.Validation("nothing was saved: the form still has the values of " + drawn + "; pick another project, then this one again")
	}
	d := views.PageData{DefaultsSaved: true}
	danger, err := h.dangerChoice(c)
	if err != nil {
		return err
	}
	autoMerge, err := checkboxValue("auto-merge", c.FormValue("automerge"))
	every, everyErr := checkboxValue("reviews", c.FormValue("review_every"))
	if err == nil {
		err = everyErr
	}
	lend := make([]string, 0, 2)
	for _, v := range c.Request().PostArgs().PeekMulti("lend_repo") {
		lend = append(lend, string(v))
	}
	if err == nil {
		err = h.defaults.Set(c.Context(), &service.DefaultsInput{
			ProjectKey: c.FormValue("project"), Mode: c.FormValue("mode"), RunnerID: c.FormValue("runner"), Repo: c.FormValue("repo"),
			AutoMerge: autoMerge, ReviewEvery: every, RequiredChecks: c.FormValue("checks"), Pipeline: c.FormValue("pipeline"), ApprovalRules: c.FormValue("approvals"), GoalRules: c.FormValue("rules"), Danger: danger, LendRepos: lend,
		})
	}
	if err != nil {
		var xe *errx.Error
		if !errors.As(err, &xe) {
			return err
		}
		d = views.PageData{DefaultsErr: err.Error(), ApprovalsText: c.FormValue("approvals"), GoalRulesText: c.FormValue("rules"), DangerPicked: danger.Value == model.DangerOn, AutoMergePicked: autoMerge, ReviewPicked: every, LendPicked: lend, ChecksText: c.FormValue("checks")}
		d.DefaultsPicked = pickedDefaults(c)
		if _, bad := model.ParseApprovalRules(d.ApprovalsText); bad != nil && bad.Error() == d.DefaultsErr {
			d.ApprovalsErr = d.DefaultsErr
		} else if _, bad := model.ParseGoalRules(d.GoalRulesText); (bad != nil && bad.Error() == d.DefaultsErr) || errors.Is(err, service.ErrGoalRulesPerson) {
			d.GoalRulesErr = d.DefaultsErr
		}
	}
	d.DefaultsProject = c.FormValue("project")
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

// pickedDefaults are the selects of the form as sent, to show them again
// beside the text after a refused save.
func pickedDefaults(c fiber.Ctx) *model.RunDefault {
	d := &model.RunDefault{Mode: c.FormValue("mode"), DefaultRepo: c.FormValue("repo"), Pipeline: c.FormValue("pipeline")}
	if id, err := bson.ObjectIDFromHex(c.FormValue("runner")); err == nil {
		d.RunnerID = &id
	}
	return d
}

// clearDefaults removes a project's run defaults (the row's Remove).
func (h *Handler) clearDefaults(c fiber.Ctx) error {
	if h.defaults == nil {
		return errx.NotFound("run defaults are not enabled")
	}
	if err := h.ownPageOnly(c); err != nil {
		return err
	}
	from, err := h.dangerChoice(c)
	if err != nil {
		return err
	}
	if err := h.defaults.Clear(c.Context(), c.Params("key"), from); err != nil {
		return err
	}
	// The form keeps the project whose values it has.
	d := views.PageData{Notice: "Run defaults removed.", DefaultsProject: c.FormValue("drawn")}
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}

// checkboxValue reads a checkbox: absent is off, "on" is on. Any other value
// is refused rather than guessed: this box turns on merging without a person.
func checkboxValue(name, v string) (bool, error) {
	switch v {
	case "":
		return false, nil
	case "on":
		return true, nil
	}
	return false, errx.Validation("unknown value for " + name + ": " + v)
}
