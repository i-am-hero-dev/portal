package model

import "unicode/utf8"

const (
	// ReviewFilesField is the stored name of CommitReview.Files.
	ReviewFilesField = "reviewCommit.files"
	// MaxReviewFiles is how many files a review keeps. A larger change has no list.
	MaxReviewFiles = 2000
	// MaxReviewFileName is the longest path of one of them, in bytes.
	MaxReviewFileName = 500
)

// ValidReviewFiles reports whether files can be stored as those of a review.
func ValidReviewFiles(files []string) bool {
	if len(files) > MaxReviewFiles {
		return false
	}
	for _, f := range files {
		if f == "" || len(f) > MaxReviewFileName || !utf8.ValidString(f) {
			return false
		}
	}
	return true
}
