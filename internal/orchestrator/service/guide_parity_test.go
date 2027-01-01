package service

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rules of a hosted run and the skill of the run by hand say the same about admission
// and which task comes first, also in the list read by hand and after every critical step has somebody.
func TestRules_TheSkillSaysTheSameOfTheLimit(t *testing.T) {
	skill, err := os.ReadFile("../../../.claude/skills/orchestrate/SKILL.md")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("the skill is not part of this tree")
	}
	require.NoError(t, err)
	// The step decides before the priority, and the steps stand in this order in each guide.
	for _, guide := range []struct {
		text, held, moves string
		order             []string
	}{
		{rules, "When every critical step has somebody, free sessions get the next task by the steps",
			"no `assign_task`/`start_run`/`unassign_task` of one that is not critical",
			[]string{"the step closest to a release, then the highest priority, then the oldest", "Steps: a PR ok at its head;",
				"a back with an open PR;", "other backs;", "a returned text;", "a new task",
				"view `available`, `unclaimed`, by step, priority, oldest first"}},
		{string(skill), "When every critical step has somebody (held, reviewed), free sessions get the next task by the steps",
			"At the limit of open pull requests, or when they cannot be counted, a task to start that is not critical is not moved: keep its assignment, unassign and tell nobody", []string{"the step closest to a release goes first, then the highest priority", "1. an open pull request with an ok",
				"2. a back with an open pull request", "3. a back without an open pull request", "4. a text that was sent back", "5. a task to start",
				"order its rows yourself by step, `priority`, then `created_at`"}},
	} {
		text := strings.Join(strings.Fields(guide.text), " ")
		for _, want := range []string{`"at the limit of open pull requests: N"`, `"open pull requests not counted"`, "moved",
			guide.held, guide.moves} {
			assert.Contains(t, text, want)
		}
		rest := text
		for _, want := range guide.order {
			_, after, found := strings.Cut(rest, want)
			if !assert.True(t, found, "%q is missing or out of order", want) {
				break
			}
			rest = after
		}
	}
}
