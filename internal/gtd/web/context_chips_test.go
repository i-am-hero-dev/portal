package web

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A filter on a tag nothing carries (an unknown name, or the tag of a done
// task) still shows as the active chip, so the page says a filter is on and
// its empty text names the filter instead of the generic "no actions".
func TestContextChips_UnknownTagFilterStaysVisible(t *testing.T) {
	snap := &gtd.Snapshot{Index: gtd.NewIndex(nil, nil, utc.Now())}
	chips := contextChips("/next", gtd.Filter{Tag: "home"}, nil, snap)

	var active []string
	for _, c := range chips {
		if c.Active {
			active = append(active, c.Label)
		}
	}
	assert.Equal(t, []string{"@home 0"}, active)

	p := ViewPage{Chips: chips}
	assert.True(t, p.filtered(), "the empty state says the filter matches nothing and offers clear")
}

// A tag that does exist keeps its one active chip (no duplicate).
func TestContextChips_KnownTagHasOneActiveChip(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Status: "todo", Tags: []taskmodel.TagPair{{Key: "home"}}}
	snap := &gtd.Snapshot{Index: gtd.NewIndex([]*taskmodel.Task{task}, nil, utc.Now())}
	chips := contextChips("/next", gtd.Filter{Tag: "home"}, []*taskmodel.Task{task}, snap)
	n := 0
	for _, c := range chips {
		if c.Active && c.Label != "ALL" {
			n++
		}
	}
	assert.Equal(t, 1, n)
}

// No tag filter: ALL is the active chip and nothing is added.
func TestContextChips_NoFilterAddsNothing(t *testing.T) {
	snap := &gtd.Snapshot{Index: gtd.NewIndex(nil, nil, utc.Now())}
	for _, c := range contextChips("/next", gtd.Filter{}, nil, snap) {
		assert.False(t, c.Active && c.Label != "ALL", c.Label)
	}
}
