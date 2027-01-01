package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// A screenshot is no test output, a @ui answer needs one, and it has to be an image of
// this very task; what passes reaches the report.
func TestMCP_ReportScenarioAnswers(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusReview
	r.work.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "test", Text: "@test\nThen ok"}, {ID: "S2", Tag: "ui", Text: "@ui\nThen it shows"}}
	shot := &attachment.Attachment{ID: bson.NewObjectID(), TaskID: r.work.ID, ContentType: "image/png"}
	other := &attachment.Attachment{ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), ContentType: "image/png"}
	text := &attachment.Attachment{ID: bson.NewObjectID(), TaskID: r.work.ID, ContentType: "text/plain"}
	files := mocks.NewAttachments(t)
	r.cfg.Attachments = files
	for _, a := range []*attachment.Attachment{shot, other, text} {
		files.EXPECT().Get(mock.Anything, a.ID.Hex()).Return(a, nil).Maybe()
	}
	r.tasks.HandOvers.EXPECT().HandedOver(mock.Anything, r.work.ID).Return(nil).Once()
	r.serve()
	report := func(answers ...map[string]any) map[string]any {
		return handOverArgs(map[string]any{"scenarios": answers})
	}
	ui := func(evidence string, files ...string) map[string]any {
		return map[string]any{"id": "S2", "result": "pass", "evidence_kind": "ui", "evidence": evidence, "attachments": files}
	}

	for want, answer := range map[string]map[string]any{
		"paste the test output as text":  {"id": "S1", "result": "pass", "evidence_kind": "test", "evidence": "--- PASS: TestA", "attachments": []string{shot.ID.Hex()}},
		"screenshot":                     ui("looked fine on the phone"),
		"is not an attachment of WORK-1": ui("", other.ID.Hex()),
		"is not an image (text/plain)":   ui("390px light", text.ID.Hex()),
	} {
		assert.Contains(t, r.refused("report_progress", report(answer)), want)
	}

	var got *taskmodel.Report
	r.reports(&got)
	r.must("report_progress", report(
		map[string]any{"id": "S1", "result": "pass", "evidence_kind": "test", "evidence": "=== RUN TestA\n--- PASS: TestA (0.01s)", "confidence": 90},
		ui("390px light", shot.ID.Hex()),
	))
	require.Len(t, got.Scenarios, 2)
	assert.Equal(t, 90, got.Scenarios[0].Confidence)
	assert.Equal(t, []string{shot.ID.Hex()}, got.Scenarios[1].Attachments)
}
