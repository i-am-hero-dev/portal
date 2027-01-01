package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
)

// Another walk at the same commit would meet the same build: it waits for a change.
func TestLook_AWrongBuildIsNotWalkedAgain(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	d.reads(r)
	wrote := d.ends(r, nil)
	require.ErrorIs(t, d.results.Finish(d.ctx, r.RunID, walk(second)), epicqa.ErrStale)
	assert.Equal(t, second, wrote.Built)

	d.holds(with(stale(r, wrote.Reason), func(c *model.Round) { c.Built = wrote.Built }), nil)
	for range 2 {
		assert.Equal(t, service.LookOver, d.look(), "no round is stored and no run is queued")
	}
	d.again()
	next := d.adds()
	d.queues("", nil)
	assert.Equal(t, service.LookWalking, d.look())
	assert.Equal(t, 2, next.Number)
}

// The build was replaced during the walk: the next round is about the new one.
func TestLook_ANewerCommitDuringTheWalk(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	d.merge(second)
	d.reads(r)
	wrote := d.ends(r, nil)
	require.ErrorIs(t, d.results.Finish(d.ctx, r.RunID, walk(first)), epicqa.ErrStale)
	assert.Empty(t, wrote.Built)

	d.holds(stale(r, wrote.Reason), nil)
	next := d.adds()
	d.queues("", nil)
	assert.Equal(t, service.LookWalking, d.look())
	assert.Equal(t, 2, next.Number)
	assert.Equal(t, second, next.SHA)
}
