package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReport(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	require.NoError(t, report(&out, []byte(`[
		{"Mode":"build","Package":"shop/a","TimeReady":"2026-12-01T10:00:00Z","TimeStart":"2026-12-01T10:00:00Z","TimeDone":"2026-12-01T10:00:02Z"},
		{"Mode":"build","Package":"shop/b","TimeReady":"2026-12-01T10:00:00Z","TimeStart":"2026-12-01T10:00:02Z","TimeDone":"2026-12-01T10:00:03.5Z"},
		{"Mode":"test run","Package":"shop/a","TimeReady":"2026-12-01T10:00:02Z","TimeStart":"2026-12-01T10:00:05Z","TimeDone":"2026-12-01T10:01:05Z"},
		{"Mode":"link","Package":"shop/c","TimeReady":"0001-01-01T00:00:00Z","TimeStart":"0001-01-01T00:00:00Z","TimeDone":"0001-01-01T00:00:00Z"}
	]`), 2))
	lines := strings.Split(out.String(), "\n")
	require.Len(t, lines, 8)
	for i, want := range []string{
		"kind steps sum last ended at",
		"test run 1 60.0s 65.0s",
		"build 2 3.5s 3.5s",
		"",
		"longest took waited began at ended at",
		"test run shop/a 60.0s 3.0s 5.0s 65.0s",
		"build shop/a 2.0s 0.0s 0.0s 2.0s",
	} {
		assert.Equal(t, want, strings.Join(strings.Fields(lines[i]), " "))
	}
}

func TestReport_NothingRan(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	require.NoError(t, report(&out, []byte(`[{"Mode":"nop"}]`), 5))
	assert.Equal(t, "no steps\n", out.String())
	require.Error(t, report(&out, []byte("{"), 5))
}
