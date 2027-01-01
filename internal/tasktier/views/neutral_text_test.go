package views

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tiercalib"
)

// A diff that matches a path only in part is neutral: it counts so, and the row and the help
// say that no tier qualified, not that no path was touched.
func TestNeutral_SaysThatNoTierQualified(t *testing.T) {
	set, issues := tasktier.ParseYAML([]byte("tiers:\n  - name: text\n    paths: [\"**/*.md\"]\n    whole_diff: true\n"))
	require.Empty(t, issues)
	got := tasktier.Classify([]string{"README.md", "a.go"}, set)
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: taskmodel.StatusDone, Tier: &tasktier.Values{
		Predicted: "text", Actual: tasktier.Actual{State: tasktier.StateComplete, Names: got.Names, Version: set.Version()},
	}}
	report := tiercalib.Compute([]*taskmodel.Task{task}, nil, nil, nil)

	assert.Equal(t, 1, report.Coverage.Neutral.N)
	assert.Zero(t, report.Coverage.Decided.N)
	assert.Zero(t, report.Coverage.Unknown.N)

	var page, help strings.Builder
	require.NoError(t, coverageRows("p", &report).Render(t.Context(), &page))
	require.NoError(t, CalibrationHelp("h").Render(t.Context(), &help))

	_, neutral, found := strings.Cut(page.String(), ">neutral</span>")
	require.True(t, found)
	neutral, _, _ = strings.Cut(neutral, ">unknown</span>")
	assert.Contains(t, neutral, "1 of 1 (100%)")
	assert.Contains(t, neutral, "diff qualified for no tier by its paths")
	assert.Contains(t, help.String(), "also when some of its files matched the paths of a <code>whole_diff</code> tier")
}
