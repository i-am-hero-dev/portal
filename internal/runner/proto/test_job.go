package proto

import "time"

// Test jobs. PathTestLease is a long poll like PathLease: 200 with a TestJob or 204.
// The hub gives a machine one job of a kind at a time. PathTestReportFmt takes a
// TestReport; 404 = the job is not this machine's any more, it stops the command.
const (
	PathTestLease     = "/api/runner/v1/tests/lease"
	PathTestReportFmt = "/api/runner/v1/tests/%s/report"
)

// States of a test job.
const (
	TestWaiting = "waiting"
	TestRunning = "running"
	TestPassed  = "passed"
	TestFailed  = "failed" // the tests ran and did not pass, or ran out of time
	TestBroken  = "broken" // nobody could run them; the reason says why
)

const (
	// MaxTestLog is how much of the end of the output is sent and stored.
	MaxTestLog = 64 << 10
	// TestSilence is how long a machine may say nothing about its job before the job is
	// given out again.
	TestSilence = 2 * time.Minute
	// MaxTestTime is the longest time limit of a test job.
	MaxTestTime = 2 * time.Hour
)

// TestJob is a command to run in a clone of the repo at the commit.
type TestJob struct {
	ID           string `json:"id"`
	Lease        int64  `json:"lease"`
	Repo         string `json:"repo"`
	SHA          string `json:"sha"`
	Kind         string `json:"kind"`
	Command      string `json:"command"`
	LimitSeconds int    `json:"limitSeconds"`
}

// TestReport is a sign of life (running), a result (passed, failed, broken) or a job
// given back (waiting). Log is the end of the output so far.
type TestReport struct {
	Lease    int64  `json:"lease"`
	State    string `json:"state"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Log      string `json:"log,omitempty"`
}
