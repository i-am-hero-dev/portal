package sender

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/sender/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// User-written title and message must not become live HTML.
func TestSender_EmailEscapesTitleAndMessage(t *testing.T) {
	var body string
	email := mocks.NewEmailSender(t)
	email.EXPECT().Send(mock.Anything, "a@example.test", mock.Anything, mock.Anything).
		Run(func(_ context.Context, _, _, got string) { body = got }).Return(nil).Once()
	s := New(email, "https://iamhero.test")
	task := &taskmodel.Task{Key: "HERO-1", Title: `<img src=x onerror=alert(1)>`, Status: "todo"}
	r := &model.Reminder{Channel: model.ChannelEmail, Target: "a@example.test", Message: `<script>alert(1)</script>`}

	require.NoError(t, s.Send(context.Background(), r, task, utc.Now()))
	assert.NotContains(t, body, "<img")
	assert.NotContains(t, body, "<script>")
	assert.Contains(t, body, "&lt;img")
}
