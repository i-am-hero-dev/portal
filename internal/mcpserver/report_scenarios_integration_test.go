//go:build integration

package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	return buf.Bytes()
}

// HERO-140: report_progress answers scenarios; a screenshot as test
// evidence, a placeholder proof and another task's attachment are refused.
func TestReportProgress_ScenarioAnswers(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	text, isErr := f.call(t, "create_task", map[string]any{
		"project_key": f.workProjectKey, "title": "answer me",
		"scenarios": []string{"@test\nScenario: a\nThen ok\ntest: TestA", "@ui\nScenario: b\nThen it shows"},
	})
	require.False(t, isErr, text)
	var out struct {
		Task struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		} `json:"task"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	tid, err := bson.ObjectIDFromHex(out.Task.ID)
	require.NoError(t, err)
	shot, err := f.attach.Add(f.owner, tid, "shot.png", tinyPNG(t))
	require.NoError(t, err)
	other, err := f.attach.Add(f.owner, mustOID(t, f.workID), "other.png", tinyPNG(t))
	require.NoError(t, err)

	report := func(answers ...map[string]any) (string, bool) {
		return f.call(t, "report_progress", map[string]any{keyArg: out.Task.Key, "summary": "s", "scenarios": answers})
	}
	text, isErr = report(map[string]any{"id": "S1", "result": "pass", "evidence_kind": "test", "evidence": "--- PASS: TestA", "attachments": []string{shot.ID.Hex()}})
	require.True(t, isErr)
	assert.Contains(t, text, "paste the test output as text")
	text, isErr = report(map[string]any{"id": "S2", "result": "pass", "evidence_kind": "ui", "evidence": "looked fine on the phone"})
	require.True(t, isErr)
	assert.Contains(t, text, "screenshot")
	text, isErr = report(map[string]any{"id": "S2", "result": "pass", "evidence_kind": "ui", "attachments": []string{other.ID.Hex()}})
	require.True(t, isErr)
	assert.Contains(t, text, "is not an attachment of "+out.Task.Key)

	text, isErr = report(
		map[string]any{"id": "S1", "result": "pass", "evidence_kind": "test", "evidence": "=== RUN TestA\n--- PASS: TestA (0.01s)", "confidence": 90},
		map[string]any{"id": "S2", "result": "pass", "evidence_kind": "ui", "attachments": []string{shot.ID.Hex()}, "evidence": "390px light"},
	)
	require.False(t, isErr, text)
}

func mustOID(t *testing.T, hex string) bson.ObjectID {
	t.Helper()
	id, err := bson.ObjectIDFromHex(hex)
	require.NoError(t, err)
	return id
}
