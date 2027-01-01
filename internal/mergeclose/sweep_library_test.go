package mergeclose_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
)

// No marker ever names the merge of a library, so the pass does not wait for one: neither
// alone, nor next to an application that is live.
func TestSweep_ALibraryIsNotWaitedFor(t *testing.T) {
	m := newMany(t)
	lib, app := mergedPR(1), mergedPR(2)
	lib.Repo = "acme/lib"
	m.add("u1", "DEMO-1", false, lib)
	m.add("u1", "DEMO-2", false, lib, app)
	m.add("u1", "DEMO-3", false, lib, app)
	for i := range m.recs["u1"][2].Commits {
		if c := &m.recs["u1"][2].Commits[i]; c.Repo == app.Repo {
			c.ReleasedAt = released
		}
	}
	open := mergedPR(4)
	open.State = model.PROpen
	m.add("u1", "DEMO-4", false, lib, open)
	found, err := m.sweep().Find(t.Context())
	require.NoError(t, err)
	var keys []string
	for _, f := range found {
		keys = append(keys, f.Key)
	}
	assert.Equal(t, []string{"DEMO-1", "DEMO-3"}, keys)
}
