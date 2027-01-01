package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HERO-131: the confirm form resends the choice with confirm=1 and offers
// a way back; the message is escaped.
func TestTaskStatusConfirm(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, TaskStatusConfirm(TaskItem{ID: "abc"}, StatusConfirm{Status: "done", Reason: "early <b>", Msg: "2 subtask(s) still open: P-3, P-5", Yes: "Close anyway", No: "Keep open", Confirmed: true}).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, `name="confirm" value="1"`)
	assert.Contains(t, out, `name="status" value="done"`)
	assert.Contains(t, out, `value="early &lt;b&gt;"`)
	assert.Contains(t, out, "2 subtask(s) still open: P-3, P-5")
	assert.Contains(t, out, ">Close anyway<")
	assert.Contains(t, out, `hx-get="/tasks/abc/inline/status"`)
}
