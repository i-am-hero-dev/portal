package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestLine_TextReviewed(t *testing.T) {
	e := &model.Event{Kind: model.EventRead, TaskKey: "DEMO-2", Detail: taskmodel.ReadingReady}
	assert.Equal(t, "DEMO-2 has its text reviewed, outcome ready", line(e))
}
