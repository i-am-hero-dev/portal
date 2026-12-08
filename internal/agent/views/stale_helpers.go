// Package views — stale_helpers.go provides helper functions for stale task
// templ components. Template data structs live in Go files per convention.
package views

import "strconv"

// intToStr converts an int to its string representation.
// Used in templ components to render numeric values.
func intToStr(n int) string { return strconv.Itoa(n) }
