// Package utc provides UTC time helpers to enforce UTC usage throughout the application.
package utc

import "time"

// MustSetUTC sets the local timezone to UTC. This function modifies the global
// time.Local variable, which affects how local time is interpreted throughout
// the application. This is typically called during application initialization
// to ensure consistent UTC handling across all time operations.
func MustSetUTC() {
	time.Local = time.UTC
}

// Now returns the current time in UTC.
func Now() time.Time {
	return time.Now().UTC()
}

// FromTime converts any time to UTC.
func FromTime(t time.Time) time.Time {
	return t.UTC()
}
