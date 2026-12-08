package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/feedback"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// Developer tools are closed to non-developers and to area-limited tokens,
// and the input is validated before any lookup.
func TestFeedbackDeveloperGate(t *testing.T) {
	fb := &feedback.Service{}
	fb.SetDevelopers([]string{"dev@example.com"}, func(_ context.Context, id string) (string, error) {
		if id == "u-dev" {
			return "dev@example.com", nil
		}
		return "user@example.com", nil
	})
	s := &Server{cfg: Config{Feedback: fb}}

	dev := tenant.Set(context.Background(), "u-dev")
	require.NoError(t, s.requireFeedbackDeveloper(dev))
	assert.ErrorIs(t, s.requireFeedbackDeveloper(tenant.Set(context.Background(), "u-1")), errNotDeveloper)
	limited := areascope.With(dev, &areascope.Scope{Areas: []string{"work"}})
	assert.Error(t, s.requireFeedbackDeveloper(limited), "area-limited token")

	_, _, err := s.listFeedback(tenant.Set(context.Background(), "u-1"), nil, ListFeedbackIn{All: true})
	assert.ErrorIs(t, err, errNotDeveloper, "all=true for a non-developer")
	_, _, err = s.listFeedback(dev, nil, ListFeedbackIn{Status: "closed"})
	assert.Error(t, err, "unknown status")
}
