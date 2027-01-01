package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	walmodel "iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/temporaltest"
)

func TestReport_EachScanLeavesOne(t *testing.T) {
	r := newRig(t)
	r.step(r.on("", ""))
	r.moves(shop, "", "a")
	r.moves(site, "", "x")
	r.reported()
	r.scan()
	require.Len(t, r.entries(), 1, "also when nothing was found")
	r.step(r.on("a", "x"))
	r.reported()
	r.scan()
	require.Len(t, r.entries(), 1)

	r.push(shop, "b", starts)
	r.push(shop, "c", starts)
	r.push(site, "y", starts)
	r.lists(shop, "a", "c", "b", "c")
	r.lists(site, "x", "y", "y")
	r.step(r.on("a", "x"))
	r.takesFindings()
	r.moves(shop, "a", "c")
	r.moves(site, "x", "y")
	r.reported()
	r.scan()
	all := r.entries()
	require.Len(t, all, 1)
	e := all[0]
	assert.Equal(t, walmodel.KindNote, e.Kind)
	assert.Equal(t, "Security scan", e.Author)
	assert.Equal(t, "Security scan: complete, findings: 3", e.Title)
	assert.Contains(t, e.Body, "- repos: 2, not read in full: 0\n- commits read: 3\n- findings: 3\n\n[Project page](https://example.com/projects/1)")
	assert.Equal(t, 3, r.log.told)
}

func TestReport_NotComplete(t *testing.T) {
	r := newRig(t)
	r.git.opens(r.id, site, nil, secscan.ErrNoAccess)
	r.step(r.on("", ""))
	r.moves(shop, "", "a")
	r.reported()
	r.scan()
	require.Len(t, r.entries(), 1)
	e := r.entries()[0]
	assert.Equal(t, "Security scan: not complete, findings: 0", e.Title)
	assert.Contains(t, e.Body, "- repos: 2, not read in full: 1\n")
	assert.Contains(t, e.Body, "- acme/site: the iamhero GitHub App cannot read this repo\n")
	assert.NotContains(t, e.Body, shop)
}

func TestReport_ADeletedProject(t *testing.T) {
	r := newRig(t)
	r.log.gone = true
	r.step(r.on("a", "x"))
	r.store.EXPECT().Finish(alice, r.id, finished).RunAndReturn(accept).Once()
	r.logs(1) // and nothing is added
	require.NoError(t, r.runIn(temporaltest.NewEnv()))
	assert.Equal(t, 1, r.log.calls, "not tried again")
	assert.Empty(t, r.entries())
}
