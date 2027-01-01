package testtrain_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/testtrain"
)

const (
	page = "internal/views/page.templ"
	goes = "internal/shop/price.go"
)

func TestPlan_AJobPerKindThatTheFilesNeed(t *testing.T) {
	for name, c := range map[string]struct {
		file     string
		complete bool
		want     []string
	}{
		"a page":                  {page, true, []string{"browser 0", "integration 0"}},
		"only Go":                 {goes, true, []string{"integration 0"}},
		"not all files are known": {goes, false, []string{"browser 0", "integration 0"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			d.readsPlan(planOf())
			d.readsRepo(shaA, c.complete, c.file)
			d.readsJobs(shaA)
			d.stores(nil)
			d.adds(shaA, c.want...)
			d.readsJobs(shaA) // what waits is no pass
			d.leaves()
			assert.Empty(t, d.plan(asks(shaA)))
			assert.Equal(t, 1, d.watched)
		})
	}
}

func TestPlan_NothingToWaitFor(t *testing.T) {
	d := newDesk(t)
	d.readsPlan(planOf())
	d.readsRepo(shaA, true, "README.md")
	d.readsJobs(shaA)
	d.stores(nil)
	d.readsJobs(shaA)
	d.leaves()
	assert.Len(t, d.plan(asks(shaA)), 1, "no kind needs it")
	assert.Zero(t, d.watched)

	d = newDesk(t)
	d.readsPlan(planOf())
	d.next(d.source.EXPECT().Kinds(mock.Anything, "acme", shop).Return(nil, nil).Call)
	d.stores(nil)
	d.leaves()
	assert.Len(t, d.plan(asks(shaA)), 1, "the repo names no kinds")
	assert.Empty(t, d.stored)

	d = newDesk(t)
	d.readsPlan(planOf())
	d.next(d.source.EXPECT().Kinds(mock.Anything, "acme", shop).Return(nil, testtrain.ErrKinds).Call)
	d.stores(nil)
	d.leaves()
	_, err := d.tries(asks(shaA))
	require.ErrorIs(t, err, testtrain.ErrKinds)
	assert.Empty(t, d.added)
}

func TestPlan_StoppedBeforeTheJobs(t *testing.T) {
	d, a := newDesk(t), asks(shaA)
	d.readsPlan(planOf())
	d.readsRepo(shaA, true, page)
	d.readsJobs(shaA)
	d.stores(nil)
	d.addsOne(shaA, "browser 0", errAway)
	_, err := d.tries(a)
	require.ErrorIs(t, err, errAway)
	require.Len(t, d.stored, 1)

	d.readsPlan(planOf(d.stored...)) // the retry goes by what the train says, not by the repo
	d.stores(nil)
	d.adds(shaA, "browser 0", "integration 0")
	d.readsJobs(shaA)
	d.leaves()
	assert.Empty(t, d.plan(a))
	assert.Len(t, d.stored, 1)
}

func TestPlan_Named(t *testing.T) {
	for _, c := range []struct {
		kinds []testtrain.Kind
		err   error
		named bool
	}{{kinds: kinds(), named: true}, {err: testtrain.ErrKinds, named: true}, {}, {err: errAway}} {
		d := newDesk(t)
		d.next(d.source.EXPECT().Kinds(mock.Anything, "acme", shop).Return(c.kinds, c.err).Call)
		named, err := d.planner().Named(t.Context(), "acme", []string{shop})
		assert.Equal(t, c.named, named)
		assert.Equal(t, errors.Is(c.err, errAway), err != nil)
	}
}

// One repo cannot be read: the commits of the other are tested, its own stay as they were.
func TestPlan_OnlyTheRepoWithTheErrorWaits(t *testing.T) {
	d, site := newDesk(t), "acme/site"
	have := has(asks(shaA), shaA)
	a := asks(shaB, "short")
	a.Heads[0].Repo = site
	d.readsPlan(planOf(have))
	d.next(d.source.EXPECT().Kinds(mock.Anything, "acme", site).Return(d.kinds, nil).Call)
	d.next(d.source.EXPECT().Files(mock.Anything, "acme", isHead(shaB)).Return([]string{goes}, true, nil).Call)
	d.next(d.jobs.EXPECT().Of(mock.Anything, "acme", site, shaB).Return(nil, nil).Call)
	d.readsRepo("short", true, "a.go")
	d.readsJobs(shaA, jobOf(&have, browser, testtrain.Waiting), jobOf(&have, integration, testtrain.Waiting))
	d.readsJobs("short")
	d.stores(nil)
	d.adds(shaB, "integration 0")
	d.next(d.jobs.EXPECT().Of(mock.Anything, "acme", site, shaB).Return(nil, nil).Call)
	d.leaves()
	_, err := d.tries(a)
	require.Error(t, err)
	require.Len(t, d.stored, 2)
	assert.Equal(t, have, d.stored[0], "it counts, and its jobs are left alone")
	assert.Equal(t, shaB, d.stored[1].SHA)
}
