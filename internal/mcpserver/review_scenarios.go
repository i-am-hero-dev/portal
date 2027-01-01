package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// ReviewPointIn is a finding as review_task takes it.
type ReviewPointIn struct {
	// CoveredBy counts on a follow-up only; the two after it are set by iamhero.
	CoveredBy   string `json:"covered_by,omitempty" jsonschema:"only on a follow_up or a new_case point: key of another task known to cover this finding"`
	Reused      bool   `json:"-"`
	Destination string `json:"-"`
	AgainAfter  string `json:"-"`
	Severity    string `json:"severity" jsonschema:"blocker (the Done is not met), should (a fault of this change that a user or production meets on a path it makes or touches; sends back in the first review only) or nit (optional, never a reason for a back)"`
	Where       string `json:"where,omitempty" jsonschema:"where you saw it: file:line with the path from the root of the repo first, else page and width, endpoint, command"`
	What        string `json:"what" jsonschema:"what is wrong, as you saw it"`
	Fix         string `json:"fix,omitempty" jsonschema:"the fix, if you know it"`
	Reached     string `json:"reached,omitempty" jsonschema:"required on a should point: how a user or production reaches it and what they see then"`
	Unfixed     bool   `json:"unfixed,omitempty" jsonschema:"true: an earlier back of this task named this point already and it is still open"`
	Scenario    string `json:"scenario,omitempty" jsonschema:"a Gherkin scenario that a test can show: @test, Scenario: name, Given the order of events, When, Then the expected behaviour, each on its own line. iamhero adds it to the task that fixes the finding: this one for a point of a back, the one that collects them for a follow_up"`
	// ScenarioID and NoTest say why there is no new scenario.
	ScenarioID string `json:"scenario_id,omitempty" jsonschema:"in place of scenario: the id (S1, S2) of a scenario that the reviewed task has already and that shows this finding"`
	NoTest     string `json:"no_test,omitempty" jsonschema:"in place of scenario: why no test can show this finding"`
	NewCase    bool   `json:"new_case,omitempty" jsonschema:"true: a new order or case of an earlier finding. It is filed as a follow-up, whatever its severity and likelihood, and sends nothing back. Never with harm or a Regression: label"`
	Path       string `json:"-"` // read from where when the verdict is saved
	// Likelihood and Harm decide whether the point sends the task back (see the model).
	Likelihood string `json:"likelihood,omitempty" jsonschema:"required on every point, a nit too: now (normal use on prod hits it today, or a test or log shows it), sometimes (a real but uncommon condition such as a retry, a restart or a slow remote) or theoretical (an order or input nobody has seen). Give the steps that lead there in what. A point sends the task back when it is now, and at any likelihood when it has a harm or a Regression: label, also a point still open; a should only in the first review of the task. The other sometimes and theoretical ones become follow-ups next to an ok. From the second review on a point with a harm or a Regression: label is severity blocker at any likelihood, never a follow-up"`
	Harm       string `json:"harm,omitempty" jsonschema:"data_loss, security, broken_main or unreviewed_ship (a merge or deploy without an ok): sends the task back at any likelihood and in any round. Leave it out otherwise"`
}

// ReviewPointIO is one finding of a stored review.
type ReviewPointIO struct {
	CoveredBy   string `json:"covered_by,omitempty"`
	Reused      bool   `json:"-"`
	Destination string `json:"-"`
	AgainAfter  string `json:"-"`
	Severity    string `json:"severity"`
	Where       string `json:"where,omitempty"`
	What        string `json:"what"`
	Fix         string `json:"fix,omitempty"`
	Reached     string `json:"reached,omitempty"`
	Unfixed     bool   `json:"unfixed,omitempty"`
	// Scenario is the test the reviewer asked for. A point of a task that has it names
	// it in ScenarioID instead; a follow-up, which another task fixes, keeps the text.
	Scenario   string `json:"scenario,omitempty"`
	ScenarioID string `json:"scenario_id,omitempty"`
	NoTest     string `json:"no_test,omitempty"`
	// NewCase is not stored: the finding is among the follow-ups.
	NewCase bool   `json:"new_case,omitempty"`
	Path    string `json:"-"` // read from where when the verdict is saved
	// Likelihood and Harm decide whether the point sends the task back (see the model).
	Likelihood string `json:"likelihood,omitempty"`
	Harm       string `json:"harm,omitempty"`
}

// maxNoTest is how long the reason of a finding without a test may be.
const maxNoTest = 500

// pointsOf are the findings as they are stored. A scenario that is none, or that no test can
// check, refuses the verdict before anything is stored. When all is set, so does a new blocker
// or should that names no scenario, given or on t already, and no reason why there is none.
func pointsOf(in []ReviewPointIn, name string, t *taskmodel.Task, all bool) (points []taskmodel.ReviewPoint, err error) {
	for i := range in {
		p := in[i]
		p.ScenarioID, p.NoTest = strings.TrimSpace(p.ScenarioID), strings.TrimSpace(p.NoTest)
		if p.Scenario, err = testScenario(p.Scenario); err != nil {
			return nil, errx.Validation(fmt.Sprintf("the scenario of %s %d: %s. Nothing was stored", name, i+1, err.Error()))
		}
		severity := strings.TrimSpace(p.Severity)
		cited := slices.IndexFunc(t.Scenarios, func(s taskmodel.Scenario) bool { return s.ID == p.ScenarioID })
		switch {
		case p.ScenarioID != "" && p.Scenario != "":
			return nil, errx.Validation(fmt.Sprintf("%s %d has a scenario and a scenario_id: give the id when the task has the scenario already, else the text. Nothing was stored", name, i+1))
		case p.ScenarioID != "" && cited < 0:
			return nil, errx.Validation(fmt.Sprintf("the scenario_id of %s %d: %s has no scenario %q. Nothing was stored", name, i+1, t.Key, p.ScenarioID))
		case p.ScenarioID != "" && t.Scenarios[cited].Decided():
			return nil, errx.Validation(fmt.Sprintf("the scenario_id of %s %d: a decision took %s out of %s, so nothing checks it. Nothing was stored", name, i+1, p.ScenarioID, t.Key))
		case utf8.RuneCountInString(p.NoTest) > maxNoTest:
			return nil, errx.Validation(fmt.Sprintf("the no_test of %s %d is longer than %d characters. Nothing was stored", name, i+1, maxNoTest))
		case all && !p.Unfixed && p.Scenario == "" && p.ScenarioID == "" && p.NoTest == "" && (severity == taskmodel.SeverityBlocker || severity == taskmodel.SeverityShould):
			return nil, errx.Validation(fmt.Sprintf("%s %d is a %s without its test: give a scenario, the scenario_id of one that %s has already, or in no_test why no test can show it. Nothing was stored", name, i+1, severity, t.Key))
		}
		if p.ScenarioID != "" { // others may edit or remove it: the finding keeps what it cited
			p.Scenario = t.Scenarios[cited].Text
		}
		points = append(points, taskmodel.ReviewPoint(p))
	}
	return points, nil
}

// testsOf are the scenarios that the reviewed task gets with the points of a back. One
// that a point cites was there already: somebody who edited it since wants it so.
func testsOf(points []taskmodel.ReviewPoint) []string {
	return textsOf(points, func(p *taskmodel.ReviewPoint) bool { return p.ScenarioID == "" })
}

// testsToFile are those that go with the follow-ups to the task that collects them, also cited
// ones, but for a cited @manual or @prod one: no test of that task can answer it. A nit is not
// filed. It gets the review as it is stored: a point may have become a follow-up.
func testsToFile(points []taskmodel.ReviewPoint) []string {
	return textsOf(points, func(p *taskmodel.ReviewPoint) bool {
		_, err := testScenario(p.Scenario)
		// A covering task is not edited, so a covered finding brings no scenario.
		return err == nil && p.Severity != taskmodel.SeverityNit && p.CoveredBy == "" && !p.Reused
	})
}

func textsOf(points []taskmodel.ReviewPoint, want func(*taskmodel.ReviewPoint) bool) (tests []string) {
	for i := range points {
		if p := &points[i]; p.Scenario != "" && want(p) && !slices.Contains(tests, p.Scenario) {
			tests = append(tests, p.Scenario)
		}
	}
	return tests
}

// testScenario is the text of a scenario that a test can check, with its tag.
func testScenario(text string) (string, error) {
	if text = strings.TrimSpace(text); text == "" {
		return "", nil
	}
	if !strings.HasPrefix(text, "@") {
		text = "@test\n" + text
	}
	p, err := taskmodel.ParseScenario(text)
	if err == nil && p.Tag != "test" {
		err = errors.New("its tag must be @test")
	}
	return text, err
}

// addScenarios puts the scenarios of a stored verdict on the task key, which fixes
// the findings. The verdict stands without them and its findings keep their text, so
// what could not be added is only said in the note.
func (s *Server) addScenarios(ctx context.Context, key string, texts []string) string {
	if len(texts) == 0 {
		return ""
	}
	// The verdict is stored: a caller that hangs up now could not repeat this.
	ctx = context.WithoutCancel(ctx)
	added, left, err := s.tryScenarios(ctx, key, texts)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("review stored without its scenarios on the task", zap.String("task", key), zap.Error(err))
		return "the scenarios were not added to " + key + ": they stand with their findings in the review"
	}
	note := fmt.Sprintf("%d scenarios added to %s", added, key)
	if left > 0 {
		note += fmt.Sprintf(", %d not: a task has at most %d. They stand with their findings in the review", left, taskmodel.MaxScenarios)
	}
	return note
}

func (s *Server) tryScenarios(ctx context.Context, key string, texts []string) (added, left int, err error) {
	ed, ok := s.cfg.Tasks.(task.ScenarioEditor)
	if !ok {
		return 0, 0, errors.New("scenarios are not available on this server")
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		return 0, 0, err
	}
	return ed.AddScenarios(ctx, t.ID.Hex(), texts)
}

// nameScenarios puts the id of the task's scenario in place of the text of each point whose
// scenario the task has now, word for word. A text that is left is not on the task: the id it
// was cited by may name another scenario by now, so it is not shown.
func nameScenarios(t *taskmodel.Task, points []ReviewPointIO) {
	for i := range points {
		p := &points[i]
		if p.ScenarioID = t.ScenarioWithText(p.Scenario); p.ScenarioID != "" {
			p.Scenario = ""
		}
	}
}
