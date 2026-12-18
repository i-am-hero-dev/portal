package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/project/model"
)

func TestProject_ReviewDue(t *testing.T) {
	created := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	p := &model.Project{CreatedAt: created}
	assert.False(t, p.ReviewDue(created.AddDate(0, 0, 6)))
	assert.True(t, p.ReviewDue(created.AddDate(0, 0, 7)), "default weekly")

	reviewed := created.AddDate(0, 0, 10)
	p.LastReviewedAt = &reviewed
	p.ReviewEveryDays = 3
	assert.False(t, p.ReviewDue(reviewed.AddDate(0, 0, 2)))
	assert.True(t, p.ReviewDue(reviewed.AddDate(0, 0, 3)))

	p.Status = model.StatusDropped
	assert.False(t, p.ReviewDue(reviewed.AddDate(0, 1, 0)), "dropped projects are not reviewed")
	p.Status = model.StatusOnHold
	assert.True(t, p.ReviewDue(reviewed.AddDate(0, 1, 0)), "someday projects still get reviewed")
}

func TestProject_Effective(t *testing.T) {
	p := &model.Project{}
	assert.Equal(t, model.TypeParallel, p.EffectiveType())
	assert.Equal(t, model.StatusActive, p.EffectiveStatus())
}
