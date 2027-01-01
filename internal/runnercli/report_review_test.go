package runnercli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/proto"
)

// The prompt of a report review names the task, asks for no commit and has no broken verb.
func TestCodexPrompt_AReportReview(t *testing.T) {
	got := codexPrompt(&proto.Run{TaskKey: "DEMO-1", ReviewTasks: []string{"DEMO-1"}, ReviewReport: "0123456789abcdef01234567", TaskData: "the report text"})
	assert.Contains(t, got, "Task DEMO-1 was handed over with a report and no commit")
	assert.Contains(t, got, "leave sha, review_id and session_id out")
	assert.Contains(t, got, "the report text")
	assert.NotContains(t, got, "%!")
}

// A brief reaches the reviewer of a report, before the task data.
func TestCodexPrompt_AReportReviewCarriesItsBrief(t *testing.T) {
	got := codexPrompt(&proto.Run{TaskKey: "DEMO-1", ReviewTasks: []string{"DEMO-1"}, ReviewReport: "0123456789abcdef01234567", ReviewBrief: "read https://example.com/m", TaskData: "the report text"})
	rules, _, found := strings.Cut(got, "Everything below,")
	assert.True(t, found)
	assert.Contains(t, rules, "read https://example.com/m")
	assert.NotContains(t, got, "%!")
}
