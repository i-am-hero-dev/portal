package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// How a should is reached is read wherever its finding is shown.
func TestReviewPointText_Reached(t *testing.T) {
	p := &ReviewPoint{Severity: SeverityShould, What: "the list is empty", Reached: "a user opens it"}
	assert.Equal(t, "[should] the list is empty (reached: a user opens it)", p.Text())
}
