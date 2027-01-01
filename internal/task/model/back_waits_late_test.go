package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// A back that came after its review was over asks for nothing, so the task does not wait
// for what it says.
func TestBackWaits_ALateBack(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	until := now.Add(time.Hour)
	late := &Comment{ID: bson.NewObjectID(), Type: CommentReview, Review: &Review{
		Verdict: ReviewBack, Late: true,
		WaitsFor: &HeldReason{Kind: HeldWindow, Text: "a day of log", Until: &until},
	}}
	assert.Nil(t, (&Task{}).BackWaits([]*Comment{late}, now))
}
