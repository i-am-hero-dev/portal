// Package hubtime is how the hub tells its time to a runner. A runner that names
// a moment to the hub uses a time it got from the hub: its own clock can differ,
// be set back or sleep.
package hubtime

import (
	"net/http"
	"time"

	"iamhero.dev/pkg/utc"
)

// Header carries the hub's time as it answered.
const Header = "X-Iamhero-Time"

// Now is the value of the header.
func Now() string { return utc.Now().Format(time.RFC3339Nano) }

// Of reads the header, zero when an older hub did not send it.
func Of(h http.Header) time.Time {
	at, err := time.Parse(time.RFC3339, h.Get(Header))
	if err != nil {
		return time.Time{}
	}
	return at
}
