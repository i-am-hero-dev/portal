package reaction

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Delivery has newer work of the task before its push was told of: whatever the order
// of the record, the fix does not count it as its own, and it gets a whole wait.
func TestNewerWorkThatNoPushNamedYet(t *testing.T) {
	unfinished := make([]string, maxFixes)
	for i := range unfinished {
		unfinished[i] = fmt.Sprintf("%040x", 0xf00+i)
	}
	for name, line := range map[string][]string{
		"after the fix in the record":     {shaB, shaC},
		"before the fix in the record":    {shaC, shaB},
		"under twenty unfinished commits": append([]string{shaB, shaC}, unfinished...),
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			for _, sha := range line {
				title := "fix: rounding (DEMO-1)"
				if slices.Contains(unfinished, sha) {
					title = "[wip] " + title
					w.commits["acme/shop"] = append(w.commits["acme/shop"], Commit{SHA: sha, At: noon.Add(3 * time.Hour)})
				}
				w.onMain(sha, title)
			}
			w.look(mainPush(shaB))
			assert.Empty(t, w.launched)
			assert.Empty(t, w.stored)
			assert.Equal(t, []string{shaC}, w.waits)

			// The same when the review was asked for before and waits for its place, also
			// with a record that took the newer commit for its own.
			for _, commits := range [][]string{{shaB}, {shaC, shaB}} {
				there, err := w.pushed().There(t.Context(), w.task, &Record{Repo: "acme/shop", SHA: shaB, Pushed: true, Commits: commits})
				require.NoError(t, err)
				assert.False(t, there)
			}

			w.look(mainPush(shaB), mainPush(shaC))
			assert.Equal(t, started(shaC), w.launched, "one review, of the newer one")
			require.Len(t, w.stored, 1)
			assert.Equal(t, []string{shaB, shaC}, w.stored[0].Commits, "it reads both")
		})
	}
}

// One review reads the newest commits of a long fix and leaves out the oldest.
func TestAReviewReadsTheNewestOfALongFix(t *testing.T) {
	w := newPushedWorld(t)
	all := make([]string, 0, maxFixes+6)
	all = append(all, shaB)
	for i := range maxFixes + 5 {
		sha := fmt.Sprintf("%040x", 0xf00+i)
		all = append(all, sha)
		w.commits["acme/shop"] = append(w.commits["acme/shop"], Commit{SHA: sha, At: noon.Add(3 * time.Hour)})
	}
	for _, sha := range all {
		w.onMain(sha, "fix: rounding (DEMO-1)")
	}
	last := all[len(all)-1]
	w.look(mainPush(last))
	assert.Equal(t, started(last), w.launched)
	require.Len(t, w.stored, 1)
	assert.Equal(t, all[len(all)-maxFixes:], w.stored[0].Commits)
}
