package runnercli

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// The hub rejects a review whose point is over 500 characters, and then the
// verdict never reaches the task.
func TestCheckVerdict_PointsFitTheHubLimit(t *testing.T) {
	long := strings.Repeat("x", 900)
	rv := checkVerdict(ReviewResult{Back: []ReviewFinding{{Severity: sevBlocking, File: "a.go", Text: long}}}, "")
	require.Len(t, rv.Points, 1)
	require.LessOrEqual(t, utf8.RuneCountInString(rv.Points[0].What), 500)
}
