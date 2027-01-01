package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A second publish of the same commit must not replace the file of the first: runners
// are offered that one with its own digest.
func TestFileKey_TwoBuildsOfOneCommit(t *testing.T) {
	const first, second = "1111111111111111aaaa", "2222222222222222aaaa"
	require.Equal(t, "runner/abc1234/1111111111111111/iamhero-darwin-arm64", fileKey("abc1234", "darwin/arm64", first))
	require.NotEqual(t, fileKey("abc1234", "darwin/arm64", first), fileKey("abc1234", "darwin/arm64", second))
}
