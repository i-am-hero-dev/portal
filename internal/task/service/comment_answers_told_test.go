package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task/model"
)

// toldPublisher keeps the revision that a page finds when it is told of the scenarios.
type toldPublisher struct {
	mockPublisher
	rev  func() int
	told []int
}

func (p *toldPublisher) Publish(ctx context.Context, evt *eventmodel.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if evt.EventType == "task.updated" && slices.Contains(evt.Meta.TaskPanels, "scenarios") {
		p.told = append(p.told, p.rev())
	}
	return nil
}

// tells replaces the publisher of the world by one that keeps what pages were told.
func (w *answersWorld) tells() *toldPublisher {
	p := &toldPublisher{rev: func() int { return w.ts.rev }}
	w.svc.publisher = p
	return p
}

// A page that shows the revision before gets its next verdict refused, so every write of the
// answers is told, once, when it is stored.
func TestAnswers_EveryWriteIsTold(t *testing.T) {
	pass := model.ScenarioResult{ID: "S1", Result: "pass"}
	back := func(w *answersWorld) *model.Comment {
		c := &model.Comment{Type: model.CommentReview, Review: &model.Review{Verdict: model.ReviewBack, SHA: worldSHA}}
		w.add(c)
		return c
	}
	for name, c := range map[string]struct {
		before, write func(t *testing.T, w *answersWorld)
	}{
		"a report": {nil, func(t *testing.T, w *answersWorld) { w.report(t, pass) }},
		"an ok":    {func(t *testing.T, w *answersWorld) { w.report(t, pass) }, func(t *testing.T, w *answersWorld) { w.ok(t, "S2") }},
		"a back on the commit of the ok": {func(t *testing.T, w *answersWorld) { w.ok(t, "S1") }, func(t *testing.T, w *answersWorld) {
			require.NoError(t, w.svc.SetReviewSHA(commentTestCtx(), back(w).ID, worldSHA))
			require.Empty(t, w.ts.answers)
		}},
		"the deletion of the ok": {func(t *testing.T, w *answersWorld) { w.ok(t, "S1") }, func(t *testing.T, w *answersWorld) {
			require.NoError(t, w.svc.Delete(commentTestCtx(), w.list[0].ID.Hex()))
			require.Empty(t, w.ts.answers)
		}},
		"the deletion of the report": {func(t *testing.T, w *answersWorld) { w.report(t, pass) }, func(t *testing.T, w *answersWorld) {
			require.NoError(t, w.svc.Delete(commentTestCtx(), w.list[0].ID.Hex()))
			require.Empty(t, w.ts.answers)
		}},
		"the name of the report an old task shows": {func(_ *testing.T, w *answersWorld) {
			w.add(&model.Comment{Type: model.CommentReport, Report: &model.Report{Scenarios: []model.ScenarioResult{pass}}})
			w.ts.answers = []model.ScenarioResult{pass}
		}, func(t *testing.T, w *answersWorld) {
			require.NoError(t, w.svc.nameAnswersReport(commentTestCtx(), &model.Task{ID: bson.NewObjectID(), LastAnswers: w.ts.answers}))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAnswersWorld(t)
			if c.before != nil {
				c.before(t, w)
			}
			was, p := w.ts.rev, w.tells()
			c.write(t, w)
			require.Equal(t, was+1, w.ts.rev, "one write")
			require.Equal(t, []int{w.ts.rev}, p.told, "told when it is stored")
		})
	}
}

// Another writer comes between the read and the write: the refused try stored nothing.
func TestAnswers_ARefusedTryIsNotTold(t *testing.T) {
	w := newAnswersWorld(t)
	p := w.tells()
	w.ts.between = func() { w.ok(t, "S2") }
	w.report(t, model.ScenarioResult{ID: "S1", Result: "pass"})
	require.Equal(t, []int{1, 2}, p.told, "the ok, then the report")

	w = newAnswersWorld(t) // the name of the report, for answers that are others by now
	w.ts.rev, w.ts.answers = 1, []model.ScenarioResult{{ID: "S1", Result: "pass"}}
	p = w.tells()
	require.NoError(t, w.svc.nameAnswersReport(commentTestCtx(), &model.Task{ID: bson.NewObjectID(), LastAnswers: w.ts.answers}))
	require.Equal(t, []int{2}, p.told, "the second try only")
}

// The connection breaks at the write: nobody knows whether it is stored, so pages look.
func TestAnswers_AWriteWhoseAnswerWasLostIsTold(t *testing.T) {
	pass, broken := model.ScenarioResult{ID: "S1", Result: "pass"}, errors.New("connection reset")
	for name, write := range map[string]func(w *answersWorld) error{
		"the answers": func(w *answersWorld) error {
			_, err := w.svc.deriveAnswers(commentTestCtx(), bson.NewObjectID(), always)
			return err
		},
		"the name of their report": func(w *answersWorld) error {
			return w.svc.nameAnswersReport(commentTestCtx(), &model.Task{ID: bson.NewObjectID(), LastAnswers: []model.ScenarioResult{pass}})
		},
	} {
		for lost, rev := range map[bool]int{true: 1, false: 0} {
			w := newAnswersWorld(t)
			w.add(&model.Comment{Type: model.CommentReport, Report: &model.Report{Scenarios: []model.ScenarioResult{pass}}})
			w.ts.fails, w.ts.lost = broken, lost
			p := w.tells()
			require.ErrorIs(t, write(w), broken, name)
			require.Equal(t, []int{rev}, p.told, "%s, stored: %t", name, lost)
		}
	}
}

func TestAnswers_ToldWhenTheCallerIsGone(t *testing.T) {
	w := newAnswersWorld(t)
	w.ok(t, "S1")
	p := w.tells()
	ctx, leave := context.WithCancel(commentTestCtx())
	w.ts.between = leave
	read := w.ts.findByIDFn
	w.ts.findByIDFn = func(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return read(ctx, id)
	}
	require.NoError(t, w.svc.Delete(ctx, w.list[0].ID.Hex()))
	require.Equal(t, []int{2}, p.told)
}

// failingCI fails at the result of one scenario; lost: it is stored, only the answer is lost.
type failingCI struct {
	*scenarioMem
	at   string
	lost bool
}

func (f *failingCI) UpsertCICheck(ctx context.Context, id bson.ObjectID, c model.CICheck) error { //nolint:gocritic // matches the ciStore interface
	if c.ScenarioID == f.at {
		if f.lost {
			_ = f.scenarioMem.UpsertCICheck(ctx, id, c)
		}
		return errors.New("no primary")
	}
	return f.scenarioMem.UpsertCICheck(ctx, id, c)
}

// One check answers two scenarios, and the write of one of its results fails.
func TestRecordCheckRun_TellsWhenAWriteFails(t *testing.T) {
	for name, c := range map[string]struct {
		at     string
		lost   bool
		stored int
	}{
		"the second": {"S2", false, 1}, "the second, only its answer": {"S2", true, 2}, "the first, only its answer": {"S1", true, 1},
	} {
		svc, mem := newScenarioFixture(t, &model.Task{ID: bson.NewObjectID(), Key: "DEMO-5", Scenarios: []model.Scenario{
			{ID: "S1", Tag: "ci", Text: "@ci\nScenario: unit\nThen green\ncheck: test"},
			{ID: "S2", Tag: "ci", Text: "@ci\nScenario: race\nThen green\ncheck: test"},
		}})
		p := &toldPublisher{rev: func() int { return len(mem.t.CIChecks) }}
		svc.storage, svc.publisher = &failingCI{mem, c.at, c.lost}, p
		err := svc.RecordCheckRun(testCtx(), mem.t.ID, delivery.CheckRun{Name: "test", SHA: "a", Conclusion: "success", At: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)})
		require.ErrorContains(t, err, "no primary", name)
		require.Equal(t, []int{c.stored}, p.told, name)
	}
}
