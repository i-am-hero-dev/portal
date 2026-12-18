package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
)

// Text a run token writes is masked; a personal token's text is stored as is (HERO-263).
func TestMaskRunInput(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	runCtx := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp})
	personal := tokenhandlers.WithToken(context.Background(), &model.Token{Name: "laptop"})
	const key = "sk-ant-abcdefghijklmnopqrstuvwxyz"
	in := ReportIn{
		TaskKey: "HERO-1", Summary: "used " + key,
		Done:    []string{"ok", "STRIPE_API_KEY=" + "whsec_abcdefgh123456"},
		Risks:   []string{"-----BEGIN PRIVATE KEY-----\nMIIEvQ\n-----END PRIVATE KEY-----"},
		Commits: []CommitIn{{Title: "Authorization: Bearer abcdefghijklmnop"}},
	}
	got := maskRunInput(runCtx, in)
	require.Equal(t, "HERO-1", got.TaskKey)
	require.Equal(t, "used ***", got.Summary)
	require.Equal(t, "ok", got.Done[0])
	require.NotContains(t, got.Done[1], "whsec_abcdefgh123456")
	require.NotContains(t, got.Risks[0], "MIIEvQ")
	require.NotContains(t, got.Commits[0].Title, "abcdefghijklmnop")

	in2 := ReportIn{Summary: "used " + key}
	require.Equal(t, in2.Summary, maskRunInput(personal, in2).Summary)
	require.Equal(t, in2.Summary, maskRunInput(context.Background(), in2).Summary)
}
