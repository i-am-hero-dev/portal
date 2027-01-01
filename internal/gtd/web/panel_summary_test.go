package web

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	remindermodel "iamhero.dev/internal/reminder/model"
)

func TestPanelSummary_LeavesSessionMessagesToTheirCard(t *testing.T) {
	render := func(list ...*remindermodel.Reminder) string {
		var buf bytes.Buffer
		require.NoError(t, PanelSummary(Panel{TaskID: "t1", Reminders: list}).Render(context.Background(), &buf))
		return buf.String()
	}
	msg := &remindermodel.Reminder{Channel: remindermodel.ChannelSession, LastStatus: "skipped: no live session"}
	assert.NotContains(t, render(msg), ">remind<")
	html := render(msg, &remindermodel.Reminder{Channel: "email", Cron: "0 9 * * 1"})
	assert.Contains(t, html, "0 9 * * 1")
	assert.NotContains(t, html, "→ session")
}
