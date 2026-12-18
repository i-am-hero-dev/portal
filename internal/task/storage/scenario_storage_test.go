//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Scenarios are set only from the revision the writer read; history is capped.
func (s *TaskStorageSuite) TestScenarios_SetOnlyFromTheRevRead() {
	ctx := tenantCtx("tenant-scen")
	t := s.newTask("tenant-scen", "SCN-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	s.Require().NoError(s.store.Update(ctx, t)) // an edited task: arrays may be null

	one := []model.Scenario{{ID: "S1", Text: "Scenario: a\nThen b", Tag: "manual"}}
	s.Require().NoError(s.store.SetScenarios(ctx, t.ID, 0, one, 1, []model.ScenarioChange{{ID: "S1", Action: model.ScenarioAdded}}))
	err := s.store.SetScenarios(ctx, t.ID, 0, nil, 1, []model.ScenarioChange{{ID: "S1", Action: model.ScenarioRemoved}})
	var de *errx.Error
	s.Require().ErrorAs(err, &de, "a writer that read rev 0 is too late")
	s.Equal(errx.KindConflict, de.Kind())

	for i := range model.MaxScenarioHistory + 5 {
		s.Require().NoError(s.store.SetScenarios(ctx, t.ID, 1+i, one, 1, []model.ScenarioChange{{ID: "S1", Action: model.ScenarioEdited}}))
	}
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.Scenarios, 1)
	s.Equal(model.MaxScenarioHistory+6, got.ScenarioRev)
	s.Equal(1, got.ScenarioSeq, "edits do not number new scenarios")
	s.Len(got.ScenarioHistory, model.MaxScenarioHistory)
	s.Require().NoError(s.store.Update(ctx, got), "a plain task update keeps the scenarios")
	again, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(again.Scenarios, 1)
}

// The latest answers are kept on the task and a plain update keeps them.
func (s *TaskStorageSuite) TestScenarios_LastAnswersKept() {
	ctx := tenantCtx("tenant-ans")
	t := s.newTask("tenant-ans", "ANS-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	ans := []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "test", Evidence: "--- PASS", Confidence: 90}}
	s.Require().NoError(s.store.SetLastAnswers(ctx, t.ID, ans, "agent-x"))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.store.Update(ctx, got))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(ans, got.LastAnswers)
}

// One CI check per scenario: a later run replaces it, an older one does not,
// a new scenario appends, and a deleted task is reported (HERO-144).
func (s *TaskStorageSuite) TestCIChecks_UpsertKeepsOnePerScenarioAndTheNewest() {
	ctx := tenantCtx("tenant-ci")
	t := s.newTask("tenant-ci", "CI-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	at := utc.Now().Truncate(time.Second)
	check := func(id string, pass bool, when time.Time) model.CICheck {
		return model.CICheck{ScenarioID: id, Name: "test", Pass: pass, Conclusion: "x", SHA: "a", At: when}
	}

	s.Require().NoError(s.store.UpsertCICheck(ctx, t.ID, check("S1", true, at)))
	s.Require().NoError(s.store.UpsertCICheck(ctx, t.ID, check("S2", true, at)))
	s.Require().NoError(s.store.UpsertCICheck(ctx, t.ID, check("S1", false, at.Add(time.Minute))), "newer replaces")
	s.Require().NoError(s.store.UpsertCICheck(ctx, t.ID, check("S1", true, at.Add(-time.Hour))), "older is a no-op, not an error")
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.CIChecks, 2)
	s.False(got.CIChecks[0].Pass)
	s.Equal("S2", got.CIChecks[1].ScenarioID)

	s.Require().NoError(s.store.Update(ctx, got), "a plain task update keeps the checks")
	again, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(again.CIChecks, 2)

	err = s.store.UpsertCICheck(tenantCtx("tenant-other"), t.ID, check("S1", true, at))
	var de *errx.Error
	s.Require().ErrorAs(err, &de, "another tenant's task is not found")
	s.Equal(errx.KindNotFound, de.Kind())
}

// A new report archives the owner's verdicts instead of erasing them, calibration
// reads both (HERO-142, HERO-143), and a verdict write touches only its own
// scenario (two quick verdicts cannot erase each other).
func (s *TaskStorageSuite) TestVerdicts_ArchivedOnReReportAndWrittenPerScenario() {
	ctx := tenantCtx("tenant-verd")
	t := s.newTask("tenant-verd", "VRD-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	log := model.ScenarioChange{ID: "S1", Action: model.VerdictRejected}
	rej := model.ScenarioVerdict{ID: "S1", Verdict: model.VerdictRejected, Claimed: "pass/test", Agent: "bot", Note: "$notAnExpression"}
	acc := model.ScenarioVerdict{ID: "S2", Verdict: model.VerdictAccepted, Claimed: "pass/test", Agent: "bot"}

	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, "S1", &rej, log))
	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, "S2", &acc, log))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Verdicts, 2, "the second verdict did not erase the first")
	s.Equal("$notAnExpression", got.VerdictOf("S1").Note, "a note starting with $ is data")

	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, "S1", nil, log), "nil clears one scenario's verdict")
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Verdicts, 1)
	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, "S1", &rej, log))

	// A new report: verdicts are cleared from the card but kept in the archive.
	s.Require().NoError(s.store.SetLastAnswers(ctx, t.ID, []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "test"}}, "bot"))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Empty(got.Verdicts)
	s.Len(got.VerdictHistory, 2)

	// The calibration read still finds the task although it has no current verdict.
	tasks, err := s.store.FindWithVerdicts(ctx)
	s.Require().NoError(err)
	s.Require().Len(tasks, 1)
	cal := model.ComputeCalibration(tasks)
	s.Equal(2, cal.Judged)
	s.Equal(1, cal.ByAgent[0].Rejected, "a rejected claim is not forgotten after the agent fixes it")
}

// An agent reads S1 and plans to add S2; the owner meanwhile edits S1
// without adding (scenarioSeq stays). The agent's list, built from the old
// S1, must be refused, not written over the owner's edit.
func (s *TaskStorageSuite) TestScenarios_AddBuiltBeforeAnEditIsRefused() {
	ctx := tenantCtx("tenant-scen")
	t := s.newTask("tenant-scen", "SCN-2", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	old := model.Scenario{ID: "S1", Text: "Scenario: a\nThen b", Tag: "manual"}
	s.Require().NoError(s.store.SetScenarios(ctx, t.ID, 0, []model.Scenario{old}, 1, []model.ScenarioChange{{ID: "S1", Action: model.ScenarioAdded}}))
	read, err := s.store.FindByID(ctx, t.ID) // the agent reads here
	s.Require().NoError(err)

	edited := old
	edited.Text = "Scenario: a\nThen the owner's words"
	s.Require().NoError(s.store.SetScenarios(ctx, t.ID, read.ScenarioRev, []model.Scenario{edited}, 1, []model.ScenarioChange{{ID: "S1", Action: model.ScenarioEdited}}))

	added := model.Scenario{ID: "S2", Text: "Scenario: c\nThen d", Tag: "manual"}
	err = s.store.SetScenarios(ctx, t.ID, read.ScenarioRev, []model.Scenario{old, added}, 2, []model.ScenarioChange{{ID: "S2", Action: model.ScenarioAdded}})
	var de *errx.Error
	s.Require().ErrorAs(err, &de, "the add was built before the owner's edit")
	s.Equal(errx.KindConflict, de.Kind())
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Scenarios, 1)
	s.Equal(edited.Text, got.Scenarios[0].Text, "the owner's edit stays")
}
