package service_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const reportWake = "its hand-over has no commit, start a report review (start_review with no sha)"

// Automatic reviews start for commits alone: a report that waits still wakes the orchestrator,
// and only a report is named as one.
func TestWake_AReportWithAutomaticReviews(t *testing.T) {
	for name, c := range map[string]struct{ automatic, report bool }{
		"automatic": {true, true}, "by hand": {false, true}, "a commit by hand": {false, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newWakes(t)
			s.reviews = c.automatic
			e := stuckUnreviewed("DEMO-2", s.now())
			e.ReportOnly = c.report
			s.stuck = append(s.stuck, e)
			s.beat()
			require.Len(t, s.texts, 2)
			require.Contains(t, s.woke(), "DEMO-2 is in review and nobody reviews it")
			assert.Equal(t, c.report, strings.Contains(s.woke(), reportWake), s.woke())
		})
	}
}
