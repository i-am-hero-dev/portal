package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidSteps(t *testing.T) {
	ok := RunStep{Name: "agent", Try: 1, Status: StepOK}
	cases := []struct {
		name  string
		steps []RunStep
		want  bool
	}{
		{"none", nil, true},
		{"one", []RunStep{ok}, true},
		{"bad name", []RunStep{{Name: "<b>", Try: 1, Status: StepOK}}, false},
		{"bad status", []RunStep{{Name: "agent", Try: 1, Status: "done"}}, false},
		{"try zero", []RunStep{{Name: "agent", Status: StepOK}}, false},
		{"long result", []RunStep{{Name: "agent", Try: 1, Status: StepOK, Result: strings.Repeat("x", 121)}}, false},
		{"too many", make([]RunStep, MaxRunSteps+1), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { assert.Equal(t, c.want, ValidSteps(c.steps)) })
	}
}
