package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Somebody changes the scenarios after they were read and before the write.
func TestAddScenarios_KeepsWhatOthersChangeMeanwhile(t *testing.T) {
	s1, s2 := model.Scenario{ID: "S1", Text: scenA, Tag: "manual"}, model.Scenario{ID: "S2", Text: scenB, Tag: "manual"}
	edited := s1
	edited.Text = "Scenario: a\nThen the owner's words"
	for name, c := range map[string]struct {
		meanwhile []model.Scenario
		seq       int
		want      []string
	}{
		"adds another":  {[]model.Scenario{s1, s2}, 2, []string{scenA, scenB, scenC}},
		"edits one":     {[]model.Scenario{edited}, 1, []string{edited.Text, scenC}},
		"removes one":   {nil, 1, []string{scenC}},
		"adds the same": {[]model.Scenario{s1, {ID: "S2", Text: scenC, Tag: "manual"}}, 2, []string{scenA, scenC}},
	} {
		t.Run(name, func(t *testing.T) {
			tk := &model.Task{ID: bson.NewObjectID(), Scenarios: []model.Scenario{s1}, ScenarioSeq: 1, ScenarioRev: 1}
			svc, mem := newScenarioFixture(t, tk)
			read, reads := mem.findByIDFn, 0
			mem.findByIDFn = func(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
				got, err := read(ctx, id)
				if reads++; reads == 1 {
					mem.t.Scenarios, mem.t.ScenarioSeq, mem.t.ScenarioRev = c.meanwhile, c.seq, 2
				}
				return got, err
			}
			_, left, err := svc.AddScenarios(testCtx(), tk.ID.Hex(), []string{scenC})
			require.NoError(t, err)
			require.Zero(t, left)
			var texts []string
			for i := range mem.t.Scenarios {
				texts = append(texts, mem.t.Scenarios[i].Text)
			}
			require.Equal(t, c.want, texts)
			for _, h := range mem.t.ScenarioHistory {
				require.True(t, h.Review, "the change is known as one of a review")
			}
		})
	}
}

func TestAddScenarios_CountsAndGivesUp(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID()}
	svc, mem := newScenarioFixture(t, tk)
	texts := make([]string, 0, model.MaxScenarios+2)
	for i := range model.MaxScenarios + 1 {
		texts = append(texts, fmt.Sprintf("Scenario: %d\nThen it holds", i))
	}
	added, left, err := svc.AddScenarios(testCtx(), tk.ID.Hex(), append(texts, texts[0]))
	require.NoError(t, err)
	require.Equal(t, []int{model.MaxScenarios, 1}, []int{added, left}, "the same text twice is one")
	added, _, err = svc.AddScenarios(testCtx(), tk.ID.Hex(), texts[:3])
	require.NoError(t, err)
	require.Zero(t, added)
	require.Equal(t, 1, mem.t.ScenarioRev, "nothing new is no write")

	// Somebody writes each time between the read and the write.
	tk = &model.Task{ID: bson.NewObjectID()}
	svc, mem = newScenarioFixture(t, tk)
	read, reads := mem.findByIDFn, 0
	mem.findByIDFn = func(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
		got, ferr := read(ctx, id)
		mem.t.ScenarioRev++
		reads++
		return got, ferr
	}
	_, _, err = svc.AddScenarios(testCtx(), tk.ID.Hex(), []string{scenA})
	require.ErrorContains(t, err, "changed meanwhile")
	require.Equal(t, addTries, reads)

	mem.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) { return nil, errors.New("no database") }
	_, _, err = svc.AddScenarios(testCtx(), tk.ID.Hex(), []string{scenA})
	require.ErrorContains(t, err, "no database")
}
