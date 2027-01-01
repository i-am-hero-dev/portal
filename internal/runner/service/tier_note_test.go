package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// notes is the tier line of the agent's prompt, or the failure to make it.
func notes(t *testing.T, note string, err error) *svcmocks.TierNotes {
	t.Helper()
	m := svcmocks.NewTierNotes(t)
	m.EXPECT().RunNote(mock.Anything, mock.Anything).Return(note, "none", err).Maybe()
	return m
}

func TestApplyTierNote(t *testing.T) {
	task := &taskmodel.Task{Key: "HERO-9"}
	runs := &Runs{cfg: RunConfig{Log: zap.NewNop()}}

	r := &model.Run{Mode: model.ModeAuto}
	runs.applyTierNote(context.Background(), task, r)
	assert.Empty(t, r.TierNote, "no tier service: no note")

	runs.SetTierNotes(notes(t, "Task tier: fix.", nil))
	runs.applyTierNote(context.Background(), task, r)
	assert.Equal(t, "Task tier: fix.", r.TierNote)
	assert.Equal(t, "none", r.TierTests)

	hands := &model.Run{Mode: model.ModeHandsOn}
	runs.applyTierNote(context.Background(), task, hands)
	assert.Empty(t, hands.TierNote, "only auto runs have the agent prompt")

	runs.SetTierNotes(notes(t, "", errors.New("db down")))
	failed := &model.Run{Mode: model.ModeAuto}
	runs.applyTierNote(context.Background(), task, failed)
	assert.Empty(t, failed.TierNote, "a failure starts the run without the line")
	assert.Empty(t, failed.TierTests, "and the project's own tests run")
}
