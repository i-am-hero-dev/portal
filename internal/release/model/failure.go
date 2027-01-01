package model

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Failure is one thing that failed in a job, from its log.
type Failure struct {
	// Test names the failing test, or else the file, the package or the part of the job.
	Test string `bson:"test"`
	// Error is its first error in one line.
	Error string `bson:"error,omitempty"`
}

// LogState says whether the log of a failed job was read; "" = there is none to read.
type LogState string

// The states of a log.
const (
	LogReading LogState = "reading"
	LogRead    LogState = "read"
	LogUnread  LogState = "unread" // it could not be read
)

// LogWait is how long the orchestrator is not told of a failure whose log is being read.
const LogWait = 2 * time.Minute

// logGivenUp is after what time a read that did not end is not waited for any more.
const logGivenUp = 30 * time.Minute

// LogAt is the state of the log at now: a read that never ended counts as failed.
func (s *Step) LogAt(now time.Time) LogState {
	if s.Log == LogReading && now.Sub(s.At) > logGivenUp {
		return LogUnread
	}
	return s.Log
}

// jobURL is the page of a job of GitHub Actions.
var jobURL = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+)/actions/runs/\d+/job/(\d+)$`)

// JobOf returns the id of the job of repo whose page url is, 0 when it is no such page.
func JobOf(repo, url string) int64 {
	m := jobURL.FindStringSubmatch(url)
	if m == nil || !strings.EqualFold(m[1], repo) {
		return 0
	}
	id, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return 0 // more digits than an id has
	}
	return id
}
