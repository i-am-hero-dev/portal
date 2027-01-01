package prpolicy

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	p, err := Parse([]byte("# rules\nrequired: true\nowner_merges:\n  - infra/\n  - scripts/deploy*\n"))
	require.NoError(t, err)
	assert.Equal(t, Policy{Required: true, OwnerMerges: []string{"infra/", "scripts/deploy*"}}, p)

	for name, tc := range map[string]struct{ body, want string }{
		"empty":           {"", "no settings"},
		"only a comment":  {"# later\n", "no settings"},
		"a list":          {"- a\n", "no settings"},
		"unknown key":     {"owner_merge:\n  - infra/\n", "line 1: owner_merge is not a setting"},
		"key twice":       {"required: true\nrequired: false\n", "line 2: required is given twice"},
		"yes is no bool":  {"required: \"yes\"\n", "must be true or false"},
		"a single path":   {"owner_merges: infra/\n", "must be a list"},
		"a path is a map": {"owner_merges:\n  - a: b\n", "list of paths"},
		"bad pattern":     {"owner_merges:\n  - \"!infra/\"\n", "cannot be taken off"},
		"broken":          {"owner_merges: [\n", "cannot be used"},
		"too large":       {strings.Repeat("#", maxBytes+1), "larger than"},
	} {
		_, err := Parse([]byte(tc.body))
		require.ErrorIs(t, err, ErrUnusable, name)
		assert.ErrorContains(t, err, tc.want, name)
	}
}

// The file of this very repo is one that iamhero can use.
func TestParse_ThisRepo(t *testing.T) {
	require.Equal(t, ".iamhero/pull-requests.yaml", Path, "the check of a pull request finds this test by the path")
	body, err := os.ReadFile("../../" + Path)
	require.NoError(t, err)
	_, err = Parse(body)
	require.NoError(t, err)
}
