package proto

// MergedBranch is a merged pull request of the run's task, as GitHub told the
// hub. A squash or rebase merge leaves no trace in git that the branch was
// merged: the runner learns it here.
type MergedBranch struct {
	Repo   string `json:"repo"`   // owner/name
	Branch string `json:"branch"` // the branch that was merged
	Head   string `json:"head"`   // the branch's last commit at the merge
	Commit string `json:"commit"` // what the merge made on the branch it went to
}
