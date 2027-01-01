package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/reaction"
)

// While a finding of any round is not filed yet, a new commit starts no round: nothing is
// stored and no run is queued. Once the filing ended, filed records hold nothing back.
func TestStart_NoneWhileFilingsArePending(t *testing.T) {
	d := newDesk(t)
	kept := d.adds()
	d.queues("", nil)
	d.start()
	kept.State = model.StateFound
	d.holds(kept, kept)
	d.merge(second)
	// One record of an older round still waits, behind one that was filed.
	d.records = []model.Filing{{State: model.FilingFiled}, {State: model.FilingPending}}

	_, err := d.rounds.Start(d.ctx, &service.Ask{EpicID: d.epic.ID, Person: "alice", Event: true})
	var later *reaction.NotNow
	require.ErrorAs(t, err, &later)
	assert.Contains(t, later.Why, "still being filed")
	assert.Len(t, d.runs, 1)

	d.records = []model.Filing{{State: model.FilingFiled}}
	d.adds()
	d.queues("", nil)
	assert.Equal(t, second, d.start().SHA)
}
