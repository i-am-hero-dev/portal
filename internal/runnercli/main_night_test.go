//go:build night

package runnercli

// The programs that the night's tests built go at the end.
func init() { atEnd = removeCLI }
