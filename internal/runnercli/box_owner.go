package runnercli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Several runners can share one machine: another account's, a test's, one
// with its own data folder. Their containers carry the same name prefixes, so
// a runner writes down the runs it starts containers for, and its startup
// sweep removes only those of the runs written down here.

// ownRunKeep is how long a run stays written down. A container of a crashed
// run is removed at the next start of the runner, long before that.
const ownRunKeep = 30 * 24 * time.Hour

func ownRunsDir(data string) string { return filepath.Join(data, "own-runs") }

// markOwnRun writes a run down before its first container starts.
func markOwnRun(data, run string) error {
	if !runIDRe.MatchString(run) {
		return fmt.Errorf("bad run id %q", run)
	}
	dir := ownRunsDir(data)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, run), nil, 0o600)
}

// ownRuns lists the runs written down and forgets the old ones.
func ownRuns(data string, now time.Time) ([]string, error) {
	entries, err := os.ReadDir(ownRunsDir(data))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []string
	for _, e := range entries {
		if !runIDRe.MatchString(e.Name()) {
			continue
		}
		if info, ierr := e.Info(); ierr == nil && now.Sub(info.ModTime()) > ownRunKeep {
			if err = os.Remove(filepath.Join(ownRunsDir(data), e.Name())); err != nil {
				return nil, err
			}
			continue
		}
		runs = append(runs, e.Name())
	}
	return runs, nil
}

// ofRuns reports whether a container or network belongs to one of these runs:
// its name holds the whole run id, or its sandbox label is the run's.
func ofRuns(runs []string, name, label string) bool {
	for _, r := range runs {
		if strings.Contains(name, r) || isAgentName(label, r) {
			return true
		}
	}
	return false
}
