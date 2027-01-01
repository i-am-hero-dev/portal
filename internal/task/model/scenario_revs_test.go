package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestScenarioRevs_ReadsBackOnlyItself(t *testing.T) {
	s := (&Task{AnswersRev: 3, ScenarioRev: 12, ChecksRev: 0}).ScenarioRevs()
	assert.Equal(t, "3.12.0", s.String())
	got, ok := ParseScenarioRevs("3.12.0")
	assert.True(t, ok)
	assert.Equal(t, s, got)
	s.Heads = HeadsText([]string{"b/b@2", "a/a@1"})
	assert.Equal(t, "3.12.0 a/a@1 b/b@2", s.String())
	got, ok = ParseScenarioRevs(s.String())
	assert.True(t, ok)
	assert.Equal(t, s, got)
	for _, text := range []string{"", "3.12.0 ", "a/a@1", "3", "3.12", "3.12.", "3.12.0.0", "3.12.x", " 3.12.0", "+3.12.0", "03.12.0", "3,12,0", "3.12.99999999999999999999"} {
		_, ok = ParseScenarioRevs(text)
		assert.False(t, ok, "%q", text)
	}
}
