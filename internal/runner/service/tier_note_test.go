package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

type stubNotes struct {
	note string
	err  error
}

func (s stubNotes) RunNote(context.Context, *taskmodel.Task) (string, error) { return s.note, s.err }

func TestApplyTierNote(t *testing.T) {
	task := &taskmodel.Task{Key: "HERO-9"}
	runs := &Runs{cfg: RunConfig{Log: zap.NewNop()}}

	r := &model.Run{Mode: model.ModeAuto}
	runs.applyTierNote(context.Background(), task, r)
	assert.Empty(t, r.TierNote, "no tier service: no note")

	runs.SetTierNotes(stubNotes{note: "Task tier: fix."})
	runs.applyTierNote(context.Background(), task, r)
	assert.Equal(t, "Task tier: fix.", r.TierNote)

	hands := &model.Run{Mode: model.ModeHandsOn}
	runs.applyTierNote(context.Background(), task, hands)
	assert.Empty(t, hands.TierNote, "only auto runs have the agent prompt")

	runs.SetTierNotes(stubNotes{err: errors.New("db down")})
	failed := &model.Run{Mode: model.ModeAuto}
	runs.applyTierNote(context.Background(), task, failed)
	assert.Empty(t, failed.TierNote, "a failure starts the run without the line")
}
