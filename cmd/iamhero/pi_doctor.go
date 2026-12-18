package main

import (
	"os"

	"iamhero.dev/internal/sessionrelay/piext"
)

// piStaleSessions counts running Pi sessions whose extension version (from
// their ping) differs from the file installed now. Pi loads the extension
// once, so after `iamhero pi install` an open session keeps the old code
// until /reload; version 0 is an extension too old to report one. With no
// installed file of ours there is nothing to compare against.
func piStaleSessions(ext string, running []int) int {
	b, err := os.ReadFile(ext) //nolint:gosec // fixed path under home
	if err != nil {
		return 0
	}
	st, installed := piext.Inspect(b)
	if st == piext.Foreign || installed == 0 {
		return 0
	}
	stale := 0
	for _, v := range running {
		if v != installed {
			stale++
		}
	}
	return stale
}
