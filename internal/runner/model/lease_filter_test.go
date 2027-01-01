package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLeaseFilter(t *testing.T) {
	t.Parallel()
	all := []string{DefaultPipeline, SessionPipeline, CodexPipeline, CodexReviews, RepairPipeline}
	runner := func(modes, pipelines []string) *Runner {
		return &Runner{Status: Status{Modes: modes, Pipelines: pipelines}}
	}

	modes, pipelines, can := LeaseFilter(runner(nil, all), false)
	assert.True(t, can)
	assert.Nil(t, modes)
	assert.Equal(t, all, pipelines)

	modes, pipelines, can = LeaseFilter(runner([]string{ModeHandsOn, ModeAuto}, all), true)
	assert.True(t, can)
	assert.Equal(t, []string{ModeAuto}, modes)
	assert.Equal(t, []string{CodexPipeline, CodexReviews}, pipelines)
	assert.Len(t, all, 5, "the runner's own list is not changed")

	for name, r := range map[string]*Runner{
		"no Codex":     runner(nil, []string{SessionPipeline}),
		"no auto mode": runner([]string{ModeHandsOn}, all),
		"older runner": runner(nil, nil),
	} {
		_, _, can = LeaseFilter(r, true)
		assert.False(t, can, name)
	}
}
