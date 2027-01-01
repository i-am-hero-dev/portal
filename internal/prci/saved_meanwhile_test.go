package prci

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

func TestRead_ARecordSavedMeanwhile(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(d *model.Delivery)
		state  string
		kept   bool
	}{
		"another change": {func(d *model.Delivery) { d.PRs[0].Title = "new" }, model.PROpen, true},
		"the merge":      {func(d *model.Delivery) { d.PRs[0].Title, d.PRs[0].State = "new", model.PRMerged }, model.PRMerged, true},
		"a push":         {func(d *model.Delivery) { d.PRs[0].Title, d.PRs[0].HeadSHA = "new", sha("c") }, model.PROpen, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, run := newWorld(t)
			w.at[sha("b")] = result(1, noon, false)
			w.refuses(tc.change)
			if tc.kept {
				w.stores(nil) // of the first run: the second one has nothing to store
			}
			for range 2 {
				require.NoError(t, run(sha("b")))
			}
			pr := w.rec.PRs[0]
			assert.Equal(t, "new", pr.Title)
			assert.Equal(t, tc.state, pr.State)
			if !tc.kept {
				assert.Equal(t, sha("c"), pr.HeadSHA)
				assert.Nil(t, pr.CI)
				return
			}
			assert.Equal(t, *result(1, noon, false), *pr.CI, "as it was written")
		})
	}
}
