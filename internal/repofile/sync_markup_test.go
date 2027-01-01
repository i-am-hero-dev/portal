package repofile_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A document of a repo is stored rendered, without anything that would run.
func TestSync_StoredDocumentRunsNothing(t *testing.T) {
	files := rendered(t, map[string]string{"plan.md": "# The plan\n\n<script>alert(2)</script> [x](javascript:alert(3))"}, "plan.md")
	assert.Contains(t, files["plan.md"].HTML, "<h3>The plan</h3>")
	assert.NotContains(t, files["plan.md"].HTML, "<script")
	assert.NotContains(t, files["plan.md"].HTML, "javascript:")
}
