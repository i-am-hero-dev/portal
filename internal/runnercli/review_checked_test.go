package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// What a reviewer names without it being a finding reaches the verdict of the task.
func TestCheckedReachesTheVerdict(t *testing.T) {
	res, err := parseReview([]byte(`{"summary":"read it","findings":[],"checked":[" a race that needs two failures "," "]}`))
	require.NoError(t, err)
	assert.Equal(t, []string{"a race that needs two failures"}, res.Checked)
	assert.Contains(t, checkVerdict(res, "").Checked, "a race that needs two failures")
	job := &proto.ReviewJob{SHA: "0123456789abcdef", Repo: "acme/shop"}
	assert.Contains(t, commitVerdict(job, &commitSource{What: "the commit"}, res).Checked, "a race that needs two failures")
	assert.Contains(t, findingsShape, `"checked"`)
}

// From the second review a prompt says one thing about where a should goes.
func TestFindingsText_OneRuleInALaterRound(t *testing.T) {
	text := findingsText(nil, "2222222222", 2)
	assert.Contains(t, text, `goes into "follow_ups"`)
	assert.NotContains(t, text, everyFinding)
	assert.NotContains(t, text, rareCase)
	assert.Contains(t, text, harmIs)
	assert.Contains(t, findingsText(nil, "2222222222", 1), everyFinding)
	after := findingsText(&model.EarlierBack{SHA: "1111111111"}, "2222222222", 2)
	assert.Contains(t, after, "1111111111..2222222222")
	assert.Contains(t, after, `goes into "follow_ups"`)
	assert.NotContains(t, after, "These findings are points")
}
