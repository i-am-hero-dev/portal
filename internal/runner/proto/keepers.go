package proto

// PathEndedRuns asks which of the runner's runs are over for good, before it
// removes what their keepers left. An older hub answers 404.
const PathEndedRuns = APIPrefix + "keepers/ended"

// MaxEndedRuns is how many runs one request may name.
const MaxEndedRuns = 500

type EndedRunsRequest struct {
	Runs []string `json:"runs"`
}

type EndedRunsReply struct {
	Ended []string `json:"ended,omitempty"`
}
