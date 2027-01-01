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

// Patterns for the path of a known system. The host is compared apart from
// them: a pattern over the whole address would also find "github.com/..." in
// the path of any other site.
var (
	// GitHub issue or PR: https://github.com/owner/repo/issues/42, .../pull/42
	reGitHubPath = regexp.MustCompile(`^/([^/]+/[^/]+)/(?:issues|pull)/(\d+)`)
	// Jira: https://myteam.atlassian.net/browse/PROJ-123
	reJiraPath = regexp.MustCompile(`^/browse/([A-Z]+-\d+)`)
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
	st, key := detect(parsed)
	return st, key, nil
}

// detect names the system an address belongs to, by its host, and the key to
// display.
func detect(u *url.URL) (source SourceType, key string) {
	host, path := strings.ToLower(u.Hostname()), u.EscapedPath()
	switch {
	case host == "github.com" || host == "www.github.com":
		if m := reGitHubPath.FindStringSubmatch(path); m != nil {
			return SourceGitHubIssue, m[1] + "#" + m[2]
		}
	// A company's own Jira can be on any domain, only its name tells it.
	case strings.HasSuffix(host, ".atlassian.net") || strings.Contains(host, "jira."):
		if m := reJiraPath.FindStringSubmatch(path); m != nil {
			return SourceJira, m[1]
		}
	case strings.HasSuffix(host, ".slack.com"):
		if strings.HasPrefix(path, "/archives/") {
			return SourceSlack, ""
		}
	}
	return SourceOther, ""
}
