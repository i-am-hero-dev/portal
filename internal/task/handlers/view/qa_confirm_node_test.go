package view

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/testfiles"
)

// htmx drops the body of an error: handlers.js has to swap in the form of a marked 409.
func TestQAConfirmSwapJS(t *testing.T) {
	testfiles.Programs(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	testfiles.Reads(t, "qa_confirm_swap_test.js", "../../../../static/js/handlers.js")
	out, err := exec.Command(node, "qa_confirm_swap_test.js").CombinedOutput() //nolint:gosec // fixed binary and a fixed repo file
	require.NoError(t, err, string(out))
}
