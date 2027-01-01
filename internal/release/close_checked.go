package release

import (
	"slices"

	taskmodel "iamhero.dev/internal/task/model"
)

// AsksCheckTask: whether the task closes depends on a task that checks it.
func (f *CloseFacts) AsksCheckTask() bool {
	answers := f.Task.MachineAnswers(f.Task.LastAnswers)
	return slices.ContainsFunc(f.Task.Scenarios, func(sc taskmodel.Scenario) bool { return unanswered(&sc, answers) }) //nolint:gocritic // a few scenarios
}

// unanswered: a manual scenario that nobody tried yet. One that failed or passed in part
// is no work for later: it says that something is wrong now.
func unanswered(sc *taskmodel.Scenario, answers []taskmodel.ScenarioResult) bool {
	return sc.Tag == "manual" && !slices.ContainsFunc(answers, func(a taskmodel.ScenarioResult) bool { return a.ID == sc.ID && a.Result != "not_run" }) //nolint:gocritic // a few answers
}

// noAnswer says that the scenario has none, and to whom it can be left.
func (f *CloseFacts) noAnswer(sc *taskmodel.Scenario, answers []taskmodel.ScenarioResult) string {
	why := "scenario " + sc.ID + " (@" + sc.Tag + ") has no answer that passes"
	if unanswered(sc, answers) {
		why += " (a task that checks it later names it in `scenarios` of its checks link)"
	}
	return why
}
