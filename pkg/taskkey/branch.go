package taskkey

import "strings"

// branchPrefix starts the name of a branch with the work of one task.
const branchPrefix = "hero/"

// Branch is the branch with the work of the task, whoever pushes it: a run or a
// session. It is the one place that spells the name. Its pull request is the
// task's own: only such a one is reviewed as the task and merged by iamhero.
func Branch(key string) string { return branchPrefix + key }

// IsBranch reports whether name is the branch of some task.
func IsBranch(name string) bool { return strings.HasPrefix(name, branchPrefix) }
