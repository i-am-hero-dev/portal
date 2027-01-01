package proto

// ReviewScope is the whole change of a review as git told it, for the prompt. ReviewFiles
// of a Run is only what the hub can keep, nil for a change too large for it, and the rule
// about what belongs to the task must not depend on that.
type ReviewScope struct {
	Files     []string // all files of the change
	Conflicts []string // the files that its merges resolved
	Merges    []string // those merges
}
