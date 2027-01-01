package release

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

func TestDecide_IsJudgeAndStandings(t *testing.T) {
	const one, two = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	commits := []model.Commit{{SHA: one, Keys: []string{"DEMO-1"}, OnBranch: true}, {SHA: two, Keys: []string{"DEMO-2"}, Parents: []string{one}, OnBranch: true}}
	ok := []Verdict{{TaskKey: "DEMO-1", SHA: one, OK: true, At: time.Unix(1, 0)}}
	for name, f := range map[string]*Facts{
		"no line":            {},
		"unknown production": {Line: &model.Line{Commits: commits}},
		"up to date":         {Line: &model.Line{Production: "p", Base: "p"}},
		"one held back":      {Line: &model.Line{Production: "p", Base: "p", Total: 2, Commits: commits, Heads: []string{one, two}}, Verdicts: ok},
	} {
		t.Run(name, func(t *testing.T) {
			got, standings := Decide(f)
			want := Judge(f)
			assert.Equal(t, want, got)
			assert.Equal(t, Standings(f, &want), standings)
			if name == "one held back" {
				require.Len(t, standings, 2)
				assert.Nil(t, standings[0].Block)
				assert.NotNil(t, standings[1].Block)
			}
		})
	}
}
