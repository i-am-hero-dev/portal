package runnercli

import "iamhero.dev/internal/runner/proto"

// dropMergedNote: once the default branch has the commit, no ReviewBase says so, and a note
// on its merge would read the parents backwards.
func dropMergedNote(r *proto.Run) {
	if r.ReviewBriefNote && r.ReviewBase == "" {
		r.ReviewBrief = ""
	}
}
