package followup

import (
	"regexp"
	"strings"

	"iamhero.dev/pkg/taskkey"
)

// A title of a follow-up names no task: a key in it ties the pull request of the
// follow-up to that task, and the release then reads that task's verdicts.
var (
	findingsPrefix = regexp.MustCompile(`^(?:Review findings(?: of [A-Z][A-Z0-9]*-[0-9]+)?:\s*)+`)
	keyInTitle     = regexp.MustCompile(`\(?\b[A-Z][A-Z0-9]*-[0-9]+\b\)?:?\s*`)
)

// followUpTitle is the title of the follow-up of a task with this title: the
// reviewed task is named in its link and description, never in the title.
func followUpTitle(reviewed, reviewedKey string) string {
	rest := findingsPrefix.ReplaceAllString(strings.TrimSpace(reviewed), "")
	rest = strings.TrimSpace(keyInTitle.ReplaceAllString(rest, ""))
	// What is left in another spelling, such as demo-1 or _DEMO-1a, still names a task.
	project, _, _ := strings.Cut(reviewedKey, "-")
	title := []rune("Review findings: " + rest)
	// The cut comes first: it can make a key of a number that was too long to be one.
	return taskkey.Mask(string(title[:min(maxTitle, len(title))]), project, "")
}
