package page

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPagesJS runs the Node tests of the answers bridge (static/js/pages.js:
// bursts of fields, failed saves, refused answers, forged senders). They are
// skipped where node is not installed.
func TestPagesJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	out, err := exec.Command(node, "bridge_test.js").CombinedOutput() //nolint:gosec // fixed binary and a fixed repo file
	require.NoError(t, err, string(out))
}
