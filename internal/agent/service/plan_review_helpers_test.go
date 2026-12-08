// Package service — plan_review_helpers_test.go contains unit tests for
// the helper functions: complexityToPriority and reindexSubtasks.
package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/agent/model"
)

func TestComplexityToPriority_AllValues(t *testing.T) {
	tests := []struct {
		name       string
		complexity model.PlanComplexity
		want       string
	}{
		{name: "low maps to low", complexity: model.ComplexityLow, want: "low"},
		{name: "medium maps to medium", complexity: model.ComplexityMedium, want: "medium"},
		{name: "high maps to high", complexity: model.ComplexityHigh, want: "high"},
		{name: "unknown defaults to medium", complexity: "unknown", want: "medium"},
		{name: "empty defaults to medium", complexity: "", want: "medium"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := complexityToPriority(tt.complexity)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReindexSubtasks_ReordersAndRemapsDeps(t *testing.T) {
	tests := []struct {
		name       string
		input      []model.PlanSubtask
		wantOrders []int
		wantDeps   [][]int // expected DependsOn for each subtask
	}{
		{
			name:       "empty slice",
			input:      []model.PlanSubtask{},
			wantOrders: nil,
			wantDeps:   nil,
		},
		{
			name: "already sequential",
			input: []model.PlanSubtask{
				{Order: 1, Title: "A"},
				{Order: 2, Title: "B", DependsOn: []int{1}},
			},
			wantOrders: []int{1, 2},
			wantDeps:   [][]int{nil, {1}},
		},
		{
			name: "gap after removal",
			input: []model.PlanSubtask{
				{Order: 1, Title: "A"},
				{Order: 3, Title: "C", DependsOn: []int{1}},
			},
			wantOrders: []int{1, 2},
			wantDeps:   [][]int{nil, {1}},
		},
		{
			name: "remaps deps to removed order",
			input: []model.PlanSubtask{
				{Order: 1, Title: "A"},
				{Order: 3, Title: "C", DependsOn: []int{2}},
			},
			wantOrders: []int{1, 2},
			// Dep on order 2 (removed) gets dropped because it's not in
			// the orderMap.
			wantDeps: [][]int{nil, {}},
		},
		{
			name: "complex remapping",
			input: []model.PlanSubtask{
				{Order: 2, Title: "B"},
				{Order: 4, Title: "D", DependsOn: []int{2}},
				{Order: 5, Title: "E", DependsOn: []int{2, 4}},
			},
			wantOrders: []int{1, 2, 3},
			wantDeps:   [][]int{nil, {1}, {1, 2}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := reindexSubtasks(tt.input)

			if len(tt.wantOrders) == 0 {
				assert.Empty(t, result)
				return
			}

			for i, st := range result {
				assert.Equal(t, tt.wantOrders[i], st.Order, "order mismatch at index %d", i)
				if tt.wantDeps[i] == nil {
					assert.Empty(t, st.DependsOn, "deps should be empty at index %d", i)
				} else {
					assert.Equal(t, tt.wantDeps[i], st.DependsOn, "deps mismatch at index %d", i)
				}
			}
		})
	}
}
