package release

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var taskKey = regexp.MustCompile(`HERO-\d+`)

// saysAll reports whether a text says what the judge does: all the commits, the newest first.
// Any number but a task key is taken for a limit.
func saysAll(text string) bool {
	all := strings.Contains(text, "all of them") || strings.Contains(text, "no limit")
	return all && strings.Contains(text, "newest first") && !regexp.MustCompile(`\d`).MatchString(taskKey.ReplaceAllString(text, ""))
}

// The guide for agents and the DoD promise as many earlier commits as the judge gives.
func TestEarlierMayShip_TheTextsMatchTheJudge(t *testing.T) {
	a, newestFirst := uncapped(t)
	require.Greater(t, len(a.Earlier), 30, "the limit that both texts once named")
	require.Equal(t, newestFirst, titles(a))

	// Whole paths from the root: by them testchanged knows that a new text needs this test.
	for name, begins := range map[string]string{
		"../../internal/mcpserver/guide.md":                                    "`earlier_may_ship` = ",
		"../../docs/dod/reviews-and-releases/which-commit-of-main-may-ship.md": "- `release_candidate` also lists `earlier_may_ship`: ",
	} {
		raw, err := os.ReadFile(name)
		if _, dod := os.Stat("../../docs/dod"); strings.Contains(name, "docs/dod") && errors.Is(dod, fs.ErrNotExist) {
			continue // the published source has no DoD
		}
		require.NoError(t, err)
		var found []string
		for l := range strings.Lines(string(raw)) {
			if text, ok := strings.CutPrefix(l, begins); ok {
				found = append(found, text)
			}
		}
		require.Len(t, found, 1, name)
		assert.True(t, saysAll(found[0]), "%s: %s", name, found[0])
	}
}

func TestSaysAll(t *testing.T) {
	assert.True(t, saysAll("every commit, newest first and with no limit (HERO-1548)"))
	for _, text := range []string{
		"the shas of the commits, newest first, at most 30.",
		"all of them, newest first, up to 30",
		"all of them, oldest first",
		"the commits, newest first",
	} {
		assert.False(t, saysAll(text), text)
	}
}
