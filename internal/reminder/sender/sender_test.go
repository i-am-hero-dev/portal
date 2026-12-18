package sender

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/reminder/model"
	taskmodel "iamhero.dev/internal/task/model"
)

type captureEmail struct{ subject, body string }

func (c *captureEmail) Send(_ context.Context, _, subject, body string) error {
	c.subject, c.body = subject, body
	return nil
}

// HERO-342: user-written title and message must not become live HTML.
func TestSender_EmailEscapesTitleAndMessage(t *testing.T) {
	cap := &captureEmail{}
	s := New(cap, "https://iamhero.test")
	task := &taskmodel.Task{Key: "HERO-1", Title: `<img src=x onerror=alert(1)>`, Status: "todo"}
	r := &model.Reminder{Channel: model.ChannelEmail, Target: "a@example.test", Message: `<script>alert(1)</script>`}

	require.NoError(t, s.Send(context.Background(), r, task, time.Now()))
	assert.NotContains(t, cap.body, "<img")
	assert.NotContains(t, cap.body, "<script>")
	assert.Contains(t, cap.body, "&lt;img")
}
