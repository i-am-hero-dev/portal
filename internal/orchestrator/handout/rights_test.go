package handout

import (
	"testing"

	"github.com/stretchr/testify/assert"

	eventmodel "iamhero.dev/internal/agentevent/model"
)

// Work and verdicts are two rights: a technical lead reviews only, an executor works only.
func TestRights_WorkAndReviewsAreApart(t *testing.T) {
	for name, c := range map[string]struct {
		row           eventmodel.SessionRow
		works, review bool
	}{
		"technical lead":  {eventmodel.SessionRow{NoWork: true}, false, true},
		"executor":        {eventmodel.SessionRow{NoReview: true}, true, false},
		"project manager": {eventmodel.SessionRow{NoWork: true, NoReview: true}, false, false},
		"unknown key":     {eventmodel.SessionRow{NoWork: true, NoReview: true, KeyUnknown: true}, false, false},
		"no role":         {eventmodel.SessionRow{}, true, true},
	} {
		assert.Equal(t, []bool{c.works, c.review}, []bool{works(&c.row), reviews(&c.row)}, name)
	}
}
