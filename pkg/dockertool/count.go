package dockertool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"iamhero.dev/pkg/utc"
)

// A run in CI says how long its tests waited for servers. Each test binary writes a file,
// with-test-servers.sh adds them up at the end, for people to read.

// noteDir is the folder as the run gave it: some tests take the shared servers away from
// themselves, and their waits count too. Empty when nobody counts.
var noteDir = countingDir()

// testedPackage is the package of this test binary, such as internal/task/storage: go test
// runs it in the folder of the package, and many have the same last name.
var testedPackage = packageIn(os.Getwd())

func packageIn(folder string, err error) string {
	for _, top := range []string{"/internal/", "/pkg/", "/cmd/"} {
		if _, after, found := strings.Cut(folder, top); err == nil && found {
			return top[1:] + after
		}
	}
	return filepath.Base(os.Args[0])
}

// countFile is there when the run has servers of its own and counts them.
const countFile = "count"

func countingDir() string {
	if dir := poolDir(); dir != "" && there(filepath.Join(dir, countFile)) {
		return dir
	}
	return ""
}

// Waited notes how long a test waited for a server. Whoever gets one for a test defers it on
// the first line, so the whole wait is noted once, however it ends: Run and the other helpers
// in between note nothing.
func Waited(kind string, since time.Time) {
	if noteDir != "" {
		write(fmt.Appendln(nil, "waited", kind, utc.Now().Sub(since).Milliseconds(), testedPackage))
	}
}

// databases are the names that this process has noted.
var databases sync.Map

// UsesDatabase notes a database of a test, once however often it is opened: one that goes
// from test to test (dockermongo.DatabaseWith) counts as one.
func UsesDatabase(name string) {
	if noteDir == "" {
		return
	}
	if _, known := databases.LoadOrStore(name, true); !known {
		write(fmt.Appendln(nil, "database", testedPackage))
	}
}

func write(lines []byte) {
	f, err := os.OpenFile(noteFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // the folder the test run was given
	if err == nil {
		_, err = f.Write(lines)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "dockertool: the time that tests waited misses one: %v\n", err)
	}
}

func noteFile() string { return filepath.Join(noteDir, "note."+strconv.Itoa(os.Getpid())) }

// Counted runs do and returns the milliseconds that it waited for servers of the kind. The
// numbers of the run get them too, also when do ends the test.
func Counted(t testing.TB, kind string, do func()) (ms int64) {
	t.Helper()
	was := noteDir
	noteDir = t.TempDir()
	defer func() {
		raw, err := os.ReadFile(noteFile())
		if noteDir = was; noteDir != "" {
			write(raw)
		}
		if err != nil {
			t.Errorf("read the notes: %v", err)
		}
		for line := range strings.Lines(string(raw)) {
			if strings.HasPrefix(line, "database ") {
				continue
			}
			var piece int64
			if _, err := fmt.Sscanf(line, "waited "+kind+" %d "+testedPackage, &piece); err != nil {
				t.Errorf("note %q: %v", line, err)
			}
			ms += piece
		}
	}()
	do()
	return ms
}

// PackageLabel names the package that started a container. The count of containers is that
// of Docker, by its events (scripts/with-test-servers.sh).
const PackageLabel = "iamhero.test.package"

func labels() map[string]string { return map[string]string{Label: "1", PackageLabel: testedPackage} }
