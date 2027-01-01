package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTextHash(t *testing.T) {
	base := func() *Task {
		return &Task{Title: "a", Description: "one\ntwo", Scenarios: []Scenario{{ID: "S1", Text: "it works", Tag: "auto"}}}
	}
	want := base().TextHash()
	same := base()
	same.Description, same.Status, same.Priority = "one\r\ntwo", StatusReview, "high"
	assert.Equal(t, want, same.TextHash())
	for name, change := range map[string]func(*Task){
		"title":         func(x *Task) { x.Title = "A" },
		"a space":       func(x *Task) { x.Description += " " },
		"scenario":      func(x *Task) { x.Scenarios[0].Text = "it works well" },
		"tag":           func(x *Task) { x.Scenarios[0].Tag = "manual" },
		"no scenario":   func(x *Task) { x.Scenarios = nil },
		"moved a piece": func(x *Task) { x.Title, x.Description = "aone", "\ntwo" },
	} {
		x := base()
		change(x)
		assert.NotEqual(t, want, x.TextHash(), name)
	}
}
