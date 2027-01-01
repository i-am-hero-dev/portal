package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

// An ok decided before a back and published after it stands before it.
func TestByDecision_ALatePublicationStandsWhereItWasDecided(t *testing.T) {
	at := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	back := &model.Comment{CreatedAt: at.Add(time.Minute), Review: &model.Review{Verdict: model.ReviewBack}}
	ok := &model.Comment{CreatedAt: at.Add(time.Hour), Review: &model.Review{Verdict: model.ReviewOK, DecidedAt: at}}
	all := []*model.Comment{back, ok}

	model.ByDecision(all)

	assert.Equal(t, []*model.Comment{ok, back}, all)
	assert.Equal(t, at, ok.CreatedAt)
}
