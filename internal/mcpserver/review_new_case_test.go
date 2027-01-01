package mcpserver

import (
	"testing"

	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

// Whoever posts a back and is refused as if it were an ok reads why.
func TestWhyOK(t *testing.T) {
	r := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{{Likelihood: "now", Severity: taskmodel.SeverityShould, What: "a late event", NewCase: true}}}
	require.NoError(t, r.Normalize())
	require.Contains(t, whyOK(r), "You posted a back")
	require.Empty(t, whyOK(&taskmodel.Review{Verdict: taskmodel.ReviewOK}))
}
