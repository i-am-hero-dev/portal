package codelimits

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	payTool = toolList + "pay.txt"
	paySays = "what agents see of pay changed"
)

func payRepo(t *testing.T) string {
	t.Helper()
	return repo(t, map[string]string{payTool: "pay\n\nPay a bill.\n", skillFile: "Pay a bill.\n"})
}

func TestChanges_AToolAndTheSkill(t *testing.T) {
	const capital = "pay\n\nPay a Bill.\n"
	for name, c := range map[string]struct{ file, text, message, want string }{
		"changed":               {payTool, "pay\n\nPay a bill today.\n", "work", paySays},
		"a new tool":            {toolList + "bill.txt", "bill\n", "work", "what agents see of bill changed"},
		"the code of a tool":    {"internal/mcpserver/pay.go", "package mcpserver\n", "work", ""},
		"with a reason":         {payTool, capital, "work\n\nSkill-Unchanged: only a capital letter", ""},
		"with an empty reason":  {payTool, capital, "work\n\nSkill-Unchanged:", paySays},
		"with a word as reason": {payTool, capital, "work\n\nSkill-Unchanged: no", paySays},
		"in the middle":         {payTool, capital, "work with Skill-Unchanged: only a capital letter", paySays},
		"only the skill":        {skillFile, "Pay with day.\n", "work", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := payRepo(t)
			put(t, root, c.file, c.text)
			if c.message == "work" {
				check(t, root, c.want) // not committed yet
			}
			commit(t, root, c.message)
			check(t, root, c.want)
		})
	}
	t.Run("a tool is gone", func(t *testing.T) {
		t.Parallel()
		root := payRepo(t)
		run(t, root, "rm", "-q", payTool)
		check(t, root, paySays)
	})
	t.Run("only another mode", func(t *testing.T) {
		t.Parallel()
		root := payRepo(t)
		require.NoError(t, os.Chmod(filepath.Join(root, filepath.FromSlash(payTool)), 0o700)) //nolint:gosec // the change under test
		check(t, root, "")
		commit(t, root, "work")
		check(t, root, "")
		put(t, root, toolList+"zoo.txt", "zoo\n")
		check(t, root, "what agents see of zoo changed")
	})
	t.Run("a reason in a commit of main is not of the branch", func(t *testing.T) {
		t.Parallel()
		root := payRepo(t)
		commit(t, root, "old\n\nSkill-Unchanged: for something else")
		run(t, root, "branch", "-f", "main")
		put(t, root, payTool, capital)
		check(t, root, paySays)
	})
	t.Run("no skill in the public repository", func(t *testing.T) {
		t.Parallel()
		root := repo(t, map[string]string{payTool: "pay\n"})
		put(t, root, payTool, capital)
		check(t, root, "")
	})
	t.Run("the change that brings the list", func(t *testing.T) {
		t.Parallel()
		root := repo(t, map[string]string{skillFile: "Pay a bill.\n"})
		put(t, root, payTool, capital)
		check(t, root, "")
	})
}

// The skill has to say something else than before, and to be there.
func TestChanges_WhatCountsAsAChangeOfTheSkill(t *testing.T) {
	for name, c := range map[string]struct {
		change func(t *testing.T, root, skill string)
		want   string
	}{
		"text":  {func(t *testing.T, root, _ string) { put(t, root, skillFile, "Pay by key.\n") }, ""},
		"gone":  {func(t *testing.T, _, skill string) { require.NoError(t, os.Remove(skill)) }, paySays},
		"empty": {func(t *testing.T, root, _ string) { put(t, root, skillFile, "\n") }, paySays},
		"mode": {func(t *testing.T, _, skill string) {
			require.NoError(t, os.Chmod(skill, 0o700)) //nolint:gosec // this is the change under test
		}, paySays},
		"spaces": {func(t *testing.T, root, _ string) { put(t, root, skillFile, "Pay  a bill.\n\n") }, paySays},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := payRepo(t)
			put(t, root, payTool, "pay\n\nPay a bill today.\n")
			c.change(t, root, filepath.Join(root, filepath.FromSlash(skillFile)))
			check(t, root, c.want)
			commit(t, root, "work")
			check(t, root, c.want)
		})
	}
}
