package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// S6 of HERO-285: tries go on while errors fall and stop after two flat
// results, or at the cap.
func TestNextTry(t *testing.T) {
	cases := []struct {
		name  string
		errs  []int
		tries int
		max   int
		again bool
	}{
		{"first red", []int{9}, 1, 6, true},
		{"falling", []int{9, 5}, 2, 6, true},
		{"falling more", []int{9, 5, 3}, 3, 6, true},
		{"one flat", []int{9, 5, 3, 3}, 4, 6, true},
		{"two flat", []int{9, 5, 3, 3, 3}, 5, 6, false},
		{"worse counts as flat", []int{3, 4, 5}, 3, 6, false},
		{"falling but capped", []int{9, 8, 7, 6, 5, 4}, 6, 6, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			again, why := nextTry(tc.errs, tc.tries, tc.max)
			assert.Equal(t, tc.again, again)
			if !again {
				assert.NotEmpty(t, why)
			}
		})
	}
}

func TestCountErrors(t *testing.T) {
	assert.Equal(t, 0, countErrors("anything", 0))
	assert.Equal(t, 1, countErrors("make: *** [x] Error 2", 2))
	assert.Equal(t, 2, countErrors("--- FAIL: TestA (0.0s)\n    --- FAIL: TestA/b (0.0s)\nFAIL\n", 1))
	assert.Equal(t, 2, countErrors("a/b.go:3:1: undefined: x\nc.go:9: missing\n", 1))
	assert.Equal(t, 7, countErrors("x.go:1:1: foo (gocritic)\n7 issues:\n* gocritic: 7\n", 1))
}

func TestMaxTriesOf(t *testing.T) {
	assert.Equal(t, defaultMaxTries, maxTriesOf(nil))
	assert.Equal(t, 10, maxTriesOf([]*VerifyPlan{{MaxTries: 10}}), "a recipe may go above the default")
	assert.Equal(t, 3, maxTriesOf([]*VerifyPlan{{MaxTries: 10}, {MaxTries: 3}}))
}

func TestStepText(t *testing.T) {
	assert.Equal(t, "agent · try 1 of 6", stepAgent(1, 6, nil))
	assert.Equal(t, "agent · try 3 of 6 · errors 9 → 5", stepAgent(3, 6, []int{9, 5}))
	assert.Equal(t, "verify · try 1", stepVerify(1, nil, nil))
	no, yes := false, true
	assert.Equal(t, "verify red · try 2 · errors 9 → 5", stepVerify(2, []int{9, 5}, &no))
	assert.Equal(t, "verify green · errors 9 → 5", stepVerify(2, []int{9, 5}, &yes))
}
