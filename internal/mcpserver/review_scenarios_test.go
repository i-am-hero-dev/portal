package mcpserver

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The verdict is stored before its scenarios are added, with their text.
func TestReviewScenarios_AFailedWriteKeepsTheText(t *testing.T) {
	const text = "@test\nScenario: a late event\nThen nothing merges"
	tk := &taskmodel.Task{Key: "DEMO-1"}
	points, err := pointsOf([]ReviewPointIn{{Severity: "blocker", What: "it merges", Scenario: text}}, "point", tk, true)
	require.NoError(t, err)
	require.Equal(t, text, points[0].Scenario)

	tasks, editor := taskmocks.NewService(t), taskmocks.NewScenarioEditor(t)
	id := bson.NewObjectID()
	tasks.EXPECT().GetByKey(mock.Anything, "DEMO-1").Return(&taskmodel.Task{ID: id}, nil)
	editor.EXPECT().AddScenarios(mock.Anything, id.Hex(), []string{text}).Return(0, 0, errors.New("no database"))
	s := &Server{cfg: Config{Logger: zap.NewNop(), Tasks: struct {
		*taskmocks.Service
		*taskmocks.ScenarioEditor
	}{tasks, editor}}}
	require.Equal(t, "the scenarios were not added to DEMO-1: they stand with their findings in the review", s.addScenarios(t.Context(), "DEMO-1", testsOf(points)))

	seen := []ReviewPointIO{ReviewPointIO(points[0])}
	nameScenarios(tk, seen)
	require.Equal(t, text, seen[0].Scenario, "the task never got it")

	// An earlier review added the same text as S1, and it was removed or edited since.
	tk.ScenarioHistory = []taskmodel.ScenarioChange{{ID: "S1", Action: taskmodel.ScenarioAdded, After: text}}
	for name, now := range map[string][]taskmodel.Scenario{"removed": nil, "edited": {{ID: "S1", Text: text + " twice"}}} {
		tk.Scenarios = now
		nameScenarios(tk, seen)
		require.Equal(t, text, seen[0].Scenario, name)
		require.Empty(t, seen[0].ScenarioID, name)
	}
	tk.Scenarios = []taskmodel.Scenario{{ID: "S1", Text: text}}
	nameScenarios(tk, seen)
	require.Equal(t, ReviewPointIO{Severity: "blocker", What: "it merges", ScenarioID: "S1"}, seen[0])
}

// A point that cites a scenario keeps the test it cited, whatever becomes of that id: an
// id is shown only while a scenario of the task is that test, word for word.
func TestCitedScenario_WhateverBecameOfIt(t *testing.T) {
	const text, other = "@test\nScenario: a late event\nThen nothing merges", "@test\nScenario: something else\nThen it holds"
	tk := &taskmodel.Task{Key: "DEMO-1", Scenarios: []taskmodel.Scenario{{ID: "S1", Text: text, Tag: "test"}, {ID: "S2", Text: "Scenario: out\nThen no", Tag: taskmodel.TagDecided}}}
	cite := func(p ReviewPointIn) ([]taskmodel.ReviewPoint, error) { //nolint:gocritic // a test
		p.Severity, p.What = "blocker", "it merges"
		return pointsOf([]ReviewPointIn{p}, "point", tk, true)
	}
	points, err := cite(ReviewPointIn{ScenarioID: " S1 "})
	require.NoError(t, err)
	require.Equal(t, []string{"S1", text}, []string{points[0].ScenarioID, points[0].Scenario})
	for want, p := range map[string]ReviewPointIn{
		`no scenario "S9"`:           {ScenarioID: "S9"},
		`no scenario "S"`:            {ScenarioID: "S"},
		"a scenario and a":           {ScenarioID: "S1", Scenario: other},
		"a decision took S2 out":     {ScenarioID: "S2"},
		"a blocker without its test": {},
	} {
		_, err = cite(p)
		require.ErrorContains(t, err, want)
	}

	for name, c := range map[string]struct {
		now      []taskmodel.Scenario
		id, text string
	}{
		"unchanged":        {[]taskmodel.Scenario{{ID: "S1", Text: text}}, "S1", ""},
		"another text":     {[]taskmodel.Scenario{{ID: "S1", Text: other}}, "", text},
		"removed":          {nil, "", text},
		"under another id": {[]taskmodel.Scenario{{ID: "S1", Text: other}, {ID: "S5", Text: text}}, "S5", ""},
	} {
		tk.Scenarios = c.now
		v := reviewView("c1", "Opus", "agent", utc.Now(), &taskmodel.Review{Points: points, FollowUps: points})
		nameScenarios(tk, v.Points)
		require.Equal(t, []string{c.id, c.text}, []string{v.Points[0].ScenarioID, v.Points[0].Scenario}, name)
		require.Equal(t, []string{"", text}, []string{v.FollowUps[0].ScenarioID, v.FollowUps[0].Scenario}, "another task fixes it")
	}
}

func TestBriefView_CutsLongScenariosOfPoints(t *testing.T) {
	b := &BriefView{Review: &BriefReview{}}
	for range 20 {
		b.Review.Points = append(b.Review.Points, ReviewPointIO{What: "it stalls", Scenario: strings.Repeat("a", 2000)})
	}
	b.cut(&cutter{out: &b.LeftOut})
	total := 0
	for _, p := range b.Review.Points {
		require.Equal(t, "it stalls", p.What)
		total += len(p.Scenario)
	}
	require.Less(t, total, 2*briefReview)
	require.Contains(t, b.LeftOut.Cut, "review")
}
