package taskread_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
)

// The refusal says whether somebody has to start the reading or it is under way.
func TestCheck_WhatTheTextLacks(t *testing.T) {
	r := newRig(t)
	var wait *taskread.TextWait
	_, err := r.svc.Check(t.Context(), r.task, "")
	require.True(t, errors.As(err, &wait))
	assert.False(t, wait.Being, "never read")

	r.task.Reading = r.read(model.ReadingReady)
	r.task.Description = "changed"
	_, err = r.svc.Check(t.Context(), r.task, "")
	require.True(t, errors.As(err, &wait))
	assert.False(t, wait.Being, "changed after the read")

	r.task.Reading = r.read("")
	r.task.Reading.ExpiresAt = time.Now().Add(time.Hour)
	_, err = r.svc.Check(t.Context(), r.task, "")
	require.True(t, errors.As(err, &wait))
	assert.True(t, wait.Being, "being read")
}
