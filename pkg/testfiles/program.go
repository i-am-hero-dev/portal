package testfiles

import (
	"os"
	"syscall"
	"testing"
)

// WriteProgram writes a program that the test runs. Tests run beside each
// other: a process that another one starts while the file is open inherits it,
// and until that process has become its own program the system refuses to run
// ours ("text file busy"). So no process starts during the write.
func WriteProgram(t testing.TB, path string, body []byte) {
	t.Helper()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := os.WriteFile(path, body, 0o755); err != nil { //nolint:gosec // a program must be executable, in the test's own folder
		t.Fatalf("testfiles: %v", err)
	}
}
