// Package testfiles tells Go's test cache about files a test uses through
// another program.
package testfiles

import (
	"os"
	"testing"
)

// Reads names files and folders of this repo that a program started by the
// test reads: a script, a page's JavaScript, the source of a binary it
// builds. Go keeps a test's result until a file the test itself opened
// changes; what a child process opens it cannot see, and it would go on
// reporting the old result. A folder stands for the files directly in it: Go
// compares the name, size and modification time of each.
func Reads(t testing.TB, paths ...string) {
	t.Helper()
	for _, p := range paths {
		f, err := os.Open(p) //nolint:gosec // paths fixed by the test
		if err != nil {
			t.Fatalf("testfiles: %v", err)
		}
		_ = f.Close()
	}
}

// ProgramsEnv holds the checksums of the installed programs that tests run
// (scripts/test-programs.sh); make sets it.
const ProgramsEnv = "TEST_PROGRAMS"

// Programs makes the result of the whole package depend on the installed
// programs, such as git. Go's test cache does not see that one was replaced, but
// it compares the variables that a test read. One test per package is enough.
// Without make the variable is empty.
func Programs(t testing.TB) {
	t.Helper()
	_ = os.Getenv(ProgramsEnv)
}
