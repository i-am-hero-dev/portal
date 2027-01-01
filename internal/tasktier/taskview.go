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
	// Reading: the repo's tier file was never read, so no tier can be judged yet.
	Reading bool
	// Behind: the gates wait, because a push of the repo is not read yet.
	Behind bool
	// Unreviewed are the tiers of the diff that ask for a review of the text before
	// the work, when the task went out without one. Information only.
	Unreviewed []string
	// Gates is the project's "tier gates" switch.
	Gates bool
}
