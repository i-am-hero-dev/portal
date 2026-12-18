package tasktier

// TaskView is what a task shows about its tier: the values, the effective
// tier under the set in force, and that set's names for the picker.
type TaskView struct {
	Values    Values
	Effective Effective
	// Source is the label of the set in force ("user", "project", "repo
	// owner/name@1a2b3c4") and Version its version; Names its tier names.
	Source  string
	Version string
	Names   []string
	// Gates is the project's "tier gates" switch.
	Gates bool
}
