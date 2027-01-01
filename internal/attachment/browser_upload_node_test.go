package attachment

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/testfiles"
)

// TestBrowserUploadJS checks validation errors and the multipart fallback.
func TestBrowserUploadJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	testfiles.Reads(t, "browser_upload_test.js", "../../static/js/app.js")
	out, err := exec.Command(node, "browser_upload_test.js").CombinedOutput() //nolint:gosec // fixed binary and a fixed repo file
	require.NoError(t, err, string(out))
}
