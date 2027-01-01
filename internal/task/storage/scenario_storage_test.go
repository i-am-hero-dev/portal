//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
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
	s.Require().NoError(s.store.ReplaceLastAnswers(ctx, t.ID, 0, &model.AnswersStep{Answers: ans, By: "agent-x"}))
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

	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, model.ScenarioRevs{}, "S1", &rej, log))
	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, model.ScenarioRevs{}, "S2", &acc, log))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Verdicts, 2, "the second verdict did not erase the first")
	s.Equal("$notAnExpression", got.VerdictOf("S1").Note, "a note starting with $ is data")

	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, model.ScenarioRevs{}, "S1", nil, log), "nil clears one scenario's verdict")
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Verdicts, 1)
	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, model.ScenarioRevs{}, "S1", &rej, log))

	// A new report: verdicts are cleared from the card but kept in the archive.
	s.Require().NoError(s.store.ReplaceLastAnswers(ctx, t.ID, got.AnswersRev, &model.AnswersStep{Answers: []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "test"}}, By: "bot", ArchiveAll: true}))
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

// Derived answers are stored only over those that were read, and leave the verdicts of the
// owner alone unless they go with the answers.
func (s *TaskStorageSuite) TestScenarios_ReplaceLastAnswers() {
	ctx := tenantCtx("tenant-scen")
	t := s.newTask("tenant-scen", "SCN-3", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	read := func() *model.Task {
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return got
	}
	fail := []model.ScenarioResult{{ID: "S1", Result: "fail"}}
	pass := []model.ScenarioResult{{ID: "S1", Result: "pass", Evidence: "$notAnExpression", By: "bot"}}
	s.Require().NoError(s.store.ReplaceLastAnswers(ctx, t.ID, 0, &model.AnswersStep{Answers: pass}), "a task from before the revision")
	s.Equal(pass, read().LastAnswers)
	s.ErrorIs(s.store.ReplaceLastAnswers(ctx, t.ID, 0, &model.AnswersStep{Answers: pass}), task.ErrAnswersChanged, "written since")

	s.Require().NoError(s.store.ReplaceLastAnswers(ctx, t.ID, 1, &model.AnswersStep{Answers: fail, By: "agent-x"}))
	rev := read().AnswersRev
	s.Require().NoError(s.store.ReplaceLastAnswers(ctx, t.ID, rev, &model.AnswersStep{Answers: fail, By: "agent-x"})) // the same answers, given again
	s.ErrorIs(s.store.ReplaceLastAnswers(ctx, t.ID, rev, &model.AnswersStep{Answers: pass}), task.ErrAnswersChanged)
	s.Equal(fail, read().LastAnswers)

	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, read().ScenarioRevs(), "S1", &model.ScenarioVerdict{ID: "S1", Verdict: model.VerdictRejected}, model.ScenarioChange{ID: "S1"}))
	s.Error(s.store.ReplaceLastAnswers(tenantCtx("tenant-other"), t.ID, read().AnswersRev, &model.AnswersStep{Answers: pass}), "a task of another tenant")
	s.Require().NoError(s.store.ReplaceLastAnswers(ctx, t.ID, read().AnswersRev, &model.AnswersStep{Answers: pass, By: "agent-x"}))
	got := read()
	s.Equal(pass, got.LastAnswers)
	s.Equal("agent-x", got.LastAnswersBy)
	s.Require().NotNil(got.VerdictOf("S1"))
	s.Equal(model.VerdictRejected, got.VerdictOf("S1").Verdict)

	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, read().ScenarioRevs(), "S11", &model.ScenarioVerdict{ID: "S11", Verdict: model.VerdictAccepted}, model.ScenarioChange{ID: "S11"}))
	s.Require().NoError(s.store.ReplaceLastAnswers(ctx, t.ID, got.AnswersRev, &model.AnswersStep{Archive: []string{"S1"}}))
	got = read()
	s.Empty(got.LastAnswers)
	s.Nil(got.VerdictOf("S1"))
	s.NotNil(got.VerdictOf("S11"), "another scenario")
	s.Len(got.VerdictHistory, 1)

	// The owner judges between the read and the write of a newer report.
	from := model.AnswersReport{ID: bson.NewObjectID(), At: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)}
	s.Require().NoError(s.store.SetVerdict(ctx, t.ID, read().ScenarioRevs(), "S1", &model.ScenarioVerdict{ID: "S1", Verdict: model.VerdictAccepted}, model.ScenarioChange{ID: "S1"}))
	s.Require().NoError(s.store.ReplaceLastAnswers(ctx, t.ID, got.AnswersRev, &model.AnswersStep{Answers: pass, Report: from, ArchiveAll: true}))
	got = read()
	s.Empty(got.Verdicts)
	s.Len(got.VerdictHistory, 3)
	s.Require().NotNil(got.AnswersReport)
	s.Equal(from.ID, got.AnswersReport.ID)
	s.True(from.At.Equal(got.AnswersReport.At))
}

// Two first runs of one scenario both miss the replace and the older one is appended
// first: the newer one is stored all the same.
func (s *TaskStorageSuite) TestUpsertCICheck_TwoFirstRunsKeepTheNewer() {
	ctx := tenantCtx("tenant-ci2")
	t := s.newTask("tenant-ci2", "CI2-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	at := utc.Now().Truncate(time.Millisecond)
	older := model.CICheck{ScenarioID: "S1", Name: "test", Pass: false, Conclusion: "x", SHA: "a", At: at}
	newer := older
	newer.Pass, newer.At = true, at.Add(time.Minute)
	storage.SetBeforeCIPush(func() {
		storage.SetBeforeCIPush(nil)
		s.Require().NoError(s.store.UpsertCICheck(ctx, t.ID, older))
	})
	defer storage.SetBeforeCIPush(nil)
	s.Require().NoError(s.store.UpsertCICheck(ctx, t.ID, newer))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.CIChecks, 1)
	s.True(got.CIChecks[0].Pass, "the newer run")
}
