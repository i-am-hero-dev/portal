package proto

import "time"

// Resolution jobs: a machine makes the remerge patch of a merge commit for a text that the
// hub writes without a clone. PathResolutionLease is a long poll: 200 with a
// ResolutionJob or 204. PathResolutionReportFmt takes a ResolutionReport; 404 = the job
// is not this machine's any more.
const (
	PathResolutionLease     = "/api/runner/v1/resolutions/lease"
	PathResolutionReportFmt = "/api/runner/v1/resolutions/%s/report"
)

// What a machine found.
const (
	ResolutionPatch       = "patch"
	ResolutionNone        = "none" // the merge is what git makes by itself
	ResolutionTooLong     = "too_long"
	ResolutionUnavailable = "unavailable" // git or the fetch failed
)

const (
	// MaxResolution is the longest patch that is sent, in bytes: no request that
	// quotes it holds more.
	MaxResolution = 16 << 10
	// ResolutionTime is how long a machine works on one job.
	ResolutionTime = time.Minute
)

// ResolutionJob names the merge commit to show.
type ResolutionJob struct {
	ID    string `json:"id"`
	Lease int64  `json:"lease"`
	Repo  string `json:"repo"`
	SHA   string `json:"sha"`
}

// ResolutionReport is the result of a job.
type ResolutionReport struct {
	Lease   int64  `json:"lease"`
	Outcome string `json:"outcome"`
	Patch   string `json:"patch,omitempty"` // only with ResolutionPatch
}
