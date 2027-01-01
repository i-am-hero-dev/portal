package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestSetVerdict_BadInput(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview, Scenarios: []model.Scenario{{ID: "S1"}}}
	svc, mem := newScenarioFixture(t, tk)
	for name, tc := range map[string]struct{ verdict, note string }{
		"a long note": {model.VerdictRejected, strings.Repeat("x", maxVerdictNote+1)},
		"unknown":     {verdict: "banana"},
	} {
		_, err := svc.SetVerdict(testCtx(), tk.ID.Hex(), model.ScenarioRevs{}, "S1", tc.verdict, tc.note)
		requireValidation(t, err)
		require.Empty(t, mem.t.Verdicts, name)
	}
}
