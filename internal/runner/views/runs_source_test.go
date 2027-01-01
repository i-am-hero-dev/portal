package views

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// The Run button shows where an outside task came from, escaped (HERO-263).
func TestRunsFragment_ShowsExternalSource(t *testing.T) {
	render := func(src string) string {
		var b strings.Builder
		require.NoError(t, RunsFragment(RunsData{TaskID: "t1", ForAgent: true, Source: src}).Render(context.Background(), &b))
		return b.String()
	}
	require.Contains(t, render("email"), "from: email")
	require.Contains(t, render("email"), "came from outside (email)")
	require.NotContains(t, render(""), "run-source")
	out := render(`<img src=x onerror=alert(1)>`)
	require.NotContains(t, out, "<img src=x")
}

func TestPendingAge(t *testing.T) {
	now := utc.Now()
	require.Equal(t, "just now", pendingAge(&model.Pairing{CreatedAt: now}))
	require.Equal(t, "3 min ago", pendingAge(&model.Pairing{CreatedAt: now.Add(-3*time.Minute - time.Second)}))
	require.Contains(t, pendingAge(&model.Pairing{CreatedAt: now.Add(-30 * time.Second)}), "s ago")
}
