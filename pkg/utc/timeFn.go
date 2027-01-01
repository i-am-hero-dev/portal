package utc

import "time"

// DefaultTimeFn returns a function that provides the current UTC time.
// The returned function can be used as a time provider in applications
// that need consistent UTC time access. This is useful for dependency
// injection or testing scenarios where you need to control time behavior.
func DefaultTimeFn() func() time.Time {
	return func() time.Time {
		return time.Now().UTC()
	}
}

// RoundedTimeFn returns a function that provides the current UTC time
// rounded down to the nearest minute. This is useful for applications
// that need time precision at the minute level, such as scheduling
// systems or time-based aggregations where second-level precision
// is not required.
func RoundedTimeFn() func() time.Time {
	return func() time.Time {
		return time.Now().UTC().Truncate(1 * time.Minute)
	}
}
