package page

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnswerLog_EscapesAgentText(t *testing.T) {
	var buf bytes.Buffer
	hostile := `<img src=x onerror=alert(1)>`
	items := []AnswerLogItem{{Page: hostile, Change: `<script>alert(1)</script> [x](javascript:alert(1))`, At: time.Now()}}
	require.NoError(t, AnswerLog(items).Render(context.Background(), &buf))
	assert.NotContains(t, buf.String(), "<img src=x")
	assert.NotContains(t, buf.String(), "<script>")

	buf.Reset()
	require.NoError(t, AnswerLog(nil).Render(context.Background(), &buf))
	assert.Empty(t, strings.TrimSpace(buf.String()), "no saved answers: nothing is shown")
}
