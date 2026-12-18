package contexts

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestDuplicates_ThresholdAndMargin replays the prod scores of HERO-319:
// disk vs computer 0.67 with the next at 0.59 is a duplicate; a cluster of
// equally close contexts is not; 0.80 is a duplicate whatever the margin.
func TestDuplicates_ThresholdAndMargin(t *testing.T) {
	r := func(scores ...float64) []Ranked {
		out := make([]Ranked, len(scores))
		for i, s := range scores {
			out[i] = Ranked{Context: Context{Name: string(rune('a' + i))}, Score: s}
		}
		return out
	}
	assert.Len(t, duplicates(r(0.67, 0.59, 0.54)), 1, "disk vs computer")
	assert.Nil(t, duplicates(r(0.67, 0.64)), "no clear winner")
	assert.Nil(t, duplicates(r(0.60, 0.40)), "below threshold")
	assert.Len(t, duplicates(r(0.85, 0.83, 0.5)), 2, "sure, both listed")
	assert.Len(t, duplicates(r(0.70)), 1, "only one context")
	assert.Nil(t, duplicates(nil))
}
