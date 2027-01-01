package page

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/testfiles"
)

// TestPagesJS runs the Node tests of the answers bridge (static/js/pages.js:
// bursts of fields, failed saves, refused answers, forged senders). They are
// skipped where node is not installed.
func TestPagesJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	testfiles.Reads(t, "bridge_test.js", "../../static/js/pages.js")
	out, err := exec.Command(node, "bridge_test.js").CombinedOutput() //nolint:gosec // fixed binary and a fixed repo file
	require.NoError(t, err, string(out))
}
