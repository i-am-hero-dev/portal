package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/feedback"
	"iamhero.dev/pkg/utc"
)

// A web report carries the page it was sent from; an agent needs it to
// understand "here" in the text. Reports without a page leave it out.
func TestFeedbackView_PageIsReturned(t *testing.T) {
	withPage := feedbackView(&feedback.Item{Title: "x", Page: "/t/HERO-12", CreatedAt: utc.Now()}, false)
	assert.Equal(t, "/t/HERO-12", withPage.Page)

	without := feedbackView(&feedback.Item{Title: "x", CreatedAt: utc.Now()}, false)
	assert.Empty(t, without.Page)
}
