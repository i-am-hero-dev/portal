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
		{"cost", []RunStep{{Name: "agent", Try: 1, Status: StepOK, CostUSD: usd(3.5)}}, true},
		{"negative cost", []RunStep{{Name: "agent", Try: 1, Status: StepOK, CostUSD: usd(-1)}}, false},
		{"huge cost", []RunStep{{Name: "agent", Try: 1, Status: StepOK, CostUSD: usd(1e9)}}, false},
		{"review cost", []RunStep{{Name: "review", Try: 1, Status: StepOK, CostUSD: usd(0.5)}}, true},
		{"verify cost", []RunStep{{Name: "verify", Try: 1, Status: StepOK, CostUSD: usd(0.5)}}, false},
		{"models", []RunStep{{Name: "agent", Try: 1, Status: StepOK, Models: []StepModel{{Model: "claude-opus-5-5", In: 1, Out: 2}}}}, true},
		{"bad model name", []RunStep{{Name: "agent", Try: 1, Status: StepOK, Models: []StepModel{{Model: "<b>"}}}}, false},
		{"negative tokens", []RunStep{{Name: "agent", Try: 1, Status: StepOK, Models: []StepModel{{Model: "m", Out: -1}}}}, false},
		{"too many models", []RunStep{{Name: "agent", Try: 1, Status: StepOK, Models: make([]StepModel, 11)}}, false},
		{"verify models", []RunStep{{Name: "verify", Try: 1, Status: StepOK, Models: []StepModel{{Model: "m"}}}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { assert.Equal(t, c.want, ValidSteps(c.steps)) })
	}
}
