package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSettings_PaceLimits(t *testing.T) {
	r, b := Settings{}.PaceLimits()
	assert.Equal(t, []int{DefaultPaceRepairsPct, DefaultPaceTakenBack}, []int{r, b})
	r, b = Settings{PaceRepairsPct: 20, PaceTakenBack: 5}.PaceLimits()
	assert.Equal(t, []int{20, 5}, []int{r, b})
}
