package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWeek_RepairsOver(t *testing.T) {
	for name, c := range map[string]struct {
		done, repairs, limit, tenths int
		over                         bool
	}{
		"at the limit":               {10, 5, 50, 500, false},
		"a part of a percent over":   {51, 26, 50, 510, true},
		"a sixth over 16":            {6, 1, 16, 167, true},
		"a sixth under 17":           {6, 1, 17, 167, false},
		"just over reads as over":    {2500, 1251, 50, 501, true},
		"just under is not over":     {2500, 1249, 50, 500, false},
		"all of them, limit 100":     {5, 5, 100, 1000, false},
		"nothing done":               {0, 0, 1, 0, false},
		"too few to judge, over all": {4, 4, 50, 1000, false},
	} {
		w := Week{Done: c.done, Repairs: c.repairs, Enough: c.done >= Min}
		assert.Equal(t, c.over, w.RepairsOver(c.limit), name)
		assert.Equal(t, c.tenths, w.RepairsTenths(), name)
	}
}
