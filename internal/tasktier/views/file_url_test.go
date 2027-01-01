package views

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

// The link to the repo's tier.yaml is built only from a plain owner/name: a
// path step must not move it to another place on github.com.
func TestFileURL_RefusesPathStepRepoNames(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	ok := &tasktier.Active{Source: tasktier.SourceRepo, Repo: "acme/app", SHA: sha}
	assert.Equal(t, "https://github.com/acme/app/blob/"+sha+"/.iamhero/tier.yaml", fileURL(ok))
	for _, repo := range []string{"../x", "acme/..", ".", "..", "./x", "acme/.", "acme/app/extra"} {
		assert.Empty(t, fileURL(&tasktier.Active{Source: tasktier.SourceRepo, Repo: repo, SHA: sha}), repo)
	}
}
