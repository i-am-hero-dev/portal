package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The script prints the end of the failed step's log after its line: that is no test failure.
func TestSetup_TheLogOfTheStepFollows(t *testing.T) {
	w := setupWorld(t, atLogin)
	w.gh.repo.logs[100] = setupLog(atLogin) +
		"2026-12-01T11:59:00.3Z ==> the last 50 lines of hub.log\n" +
		`2026-12-01T11:59:00.4Z {"level":"error","msg":"login failed","error":"status 500","stacktrace":"main.go:12"}` + "\n" +
		"2026-12-01T11:59:00.5Z 2026/12/01 11:58:59 http: panic serving 127.0.0.1:50000: boom\n"

	assert.Equal(t, ActionWait, w.run(t).Action)

	w.onceByLabel(t, "")
}
