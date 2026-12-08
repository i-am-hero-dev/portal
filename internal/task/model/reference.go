// Package model — reference.go defines external reference links attached to tasks.
// References connect tasks to external systems (Jira, GitHub, Slack) and are stored
// as an embedded array in the task document, not a separate collection.
package model

import (
	"net/url"
	"regexp"
	"strings"
	"time"

	"iamhero.dev/pkg/errx"
)

// SourceType identifies the external system a reference link points to.
type SourceType string

const (
	SourceJira        SourceType = "jira"
	SourceGitHubIssue SourceType = "github-issue"
	SourceSlack       SourceType = "slack"
	SourceOther       SourceType = "other"
)

// MaxReferenceLabelLength is the maximum allowed length for a reference label.
const MaxReferenceLabelLength = 200

// Domain errors for reference validation.
var (
	ErrReferenceURLRequired  = errx.Validation("reference URL is required")
	ErrReferenceURLInvalid   = errx.Validation("reference URL must be a valid https:// URL")
	ErrReferenceDuplicate    = errx.Validation("reference with this URL already exists on this task")
	ErrReferenceLabelTooLong = errx.Validation("reference label must be 200 characters or less")
)

// Reference represents an external link attached to a task.
// Stored as an embedded array in the task document (not a separate collection).
type Reference struct {
	URL          string     `bson:"url"          json:"url"`
	Label        string     `bson:"label"        json:"label"`
	SourceType   SourceType `bson:"sourceType"   json:"sourceType"`
	ExtractedKey string     `bson:"extractedKey" json:"extractedKey"`
	AddedAt      time.Time  `bson:"addedAt"      json:"addedAt"`
	AddedBy      string     `bson:"addedBy"      json:"addedBy"`
}

// Regex patterns for detecting source types from URLs.
var (
	// GitHub Issue: https://github.com/owner/repo/issues/42
	reGitHubIssue = regexp.MustCompile(`github\.com/([^/]+/[^/]+)/issues/(\d+)`)
	// GitHub PR: https://github.com/owner/repo/pull/42
	reGitHubPR = regexp.MustCompile(`github\.com/([^/]+/[^/]+)/pull/(\d+)`)
	// Jira (Atlassian Cloud): https://myteam.atlassian.net/browse/PROJ-123
	reJiraAtlassian = regexp.MustCompile(`atlassian\.net/browse/([A-Z]+-\d+)`)
	// Jira (self-hosted): https://jira.example.com/browse/PROJ-123
	reJiraSelfHosted = regexp.MustCompile(`jira\.[^/]+/browse/([A-Z]+-\d+)`)
	// Slack: https://myworkspace.slack.com/archives/C12345/p67890
	reSlack = regexp.MustCompile(`slack\.com/archives/`)
)

// ValidateAndDetect validates a URL (must be https://, parseable) and detects
// the source type with an extracted key for display.
// Returns ErrReferenceURLRequired for empty input, ErrReferenceURLInvalid for
// non-https or unparseable URLs.
func ValidateAndDetect(rawURL string) (SourceType, string, error) {
	if strings.TrimSpace(rawURL) == "" {
		return "", "", ErrReferenceURLRequired
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", "", ErrReferenceURLInvalid
	}
	return detectFromURL(rawURL)
}

// detectFromURL applies regex patterns to determine the source type and extract a display key.
func detectFromURL(rawURL string) (SourceType, string, error) {
	if m := reGitHubIssue.FindStringSubmatch(rawURL); len(m) == 3 {
		return SourceGitHubIssue, m[1] + "#" + m[2], nil
	}
	if m := reGitHubPR.FindStringSubmatch(rawURL); len(m) == 3 {
		return SourceGitHubIssue, m[1] + "#" + m[2], nil
	}
	if m := reJiraAtlassian.FindStringSubmatch(rawURL); len(m) == 2 {
		return SourceJira, m[1], nil
	}
	if m := reJiraSelfHosted.FindStringSubmatch(rawURL); len(m) == 2 {
		return SourceJira, m[1], nil
	}
	if reSlack.MatchString(rawURL) {
		return SourceSlack, "", nil
	}
	return SourceOther, "", nil
}
