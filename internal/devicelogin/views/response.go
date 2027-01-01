// Package views renders the device sign-in pages: the new browser's
// waiting page and the approval pages on the signed-in device.
package views

// WaitData is the new browser's "waiting for approval" page.
type WaitData struct {
	// UserCode is shown as XXXX-XXXX for comparison.
	UserCode string
	// ExpiresUnix is when the request ends (for the countdown).
	ExpiresUnix int64
	// Ended is set when there is no live request (expired, cookie lost).
	Ended bool
}

// ApproveData is the approval page on the signed-in device.
type ApproveData struct {
	LookupID string
	// UserCode is shown as XXXX-XXXX: "does the laptop show this?".
	UserCode string
	// Device is the short browser/OS label; UserAgent the raw header
	// (untrusted, shown escaped and cut short).
	Device    string
	UserAgent string
	IP        string
	// RequestedAt is the request time in UTC, preformatted.
	RequestedAt string
	// Areas are the areas that can be granted.
	Areas []string
	// LimitedTo is set when the approving session is itself area-limited:
	// "all areas" is not offered and only these areas can be chosen.
	LimitedTo []string
	// Selected keeps the user's choices when the form is shown again with an error.
	SelectedAreas map[string]bool
	OnlyAreas     bool
	Days          int
	Error         string
}

// CodeData is the page where a code is typed instead of scanning the QR.
type CodeData struct {
	Error string
}

// DoneData is the result page after approving or denying.
type DoneData struct {
	Approved bool
	Device   string
	// Scope describes what was granted ("all areas" or "Work").
	Scope string
}

// AllowedDays are the offered session lengths.
var AllowedDays = []int{1, 7, 30}

func dayLabel(d int) string {
	if d == 1 {
		return "1 day"
	}
	return itoa(d) + " days"
}
