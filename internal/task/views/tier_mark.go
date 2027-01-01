package views

import (
	"strings"

	"iamhero.dev/internal/tasktier"
)

// TierMark is the small tier chip of a subtask row: the tier names in force
// and, when they are not trusted for gating, the same short state the task
// header shows ("diff not read yet"). Nil on a TaskItem means no chip.
type TierMark struct {
	Names      string // tier names joined with ", "; empty when none applies yet
	State      string // chip text next to the names; empty when the tier is trusted
	StateTitle string // hover text of the state chip
}

// TierMarkOf builds the chip from a resolved tier, or nil when the task has
// no tier in force: a project without a confirmed repo gates nothing, and a
// row of greyed stored values would only be noise in a list.
func TierMarkOf(v *tasktier.TaskView) *TierMark {
	if !v.Effective.Applies {
		return nil
	}
	m := &TierMark{Names: strings.Join(v.Effective.Names, ", ")}
	if !v.Effective.Known && v.Effective.Applies {
		m.State, m.StateTitle = tasktier.UnknownLabel(v)
	}
	return m
}

// ClaimShort is the claim chip text: the actor's short name, the part before
// the first " · ". Agents are named like "claude hook · key a1b2c3 · session
// 1000-2000"; the rest is for the hover title and screen readers, where the
// full name stays reachable.
func ClaimShort(name string) string {
	short, _, _ := strings.Cut(name, " · ")
	return strings.TrimSpace(short)
}
