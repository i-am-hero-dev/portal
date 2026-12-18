// Package proto is the wire format of `iamhero login`: paths and JSON bodies
// shared by the hub handlers and the CLI, so one spelling covers both ends.
// It imports nothing heavy, which keeps the CLI binary small.
package proto

// Paths of the login pairing. Both are public: the machine has no
// credentials yet; the secret of the pairing is its credential.
const (
	PathStart = "/api/hooklogin/start"
	PathPoll  = "/api/hooklogin/poll"
)

// ApprovePath is the page where the signed-in owner types the code.
const ApprovePath = "/settings/hook-login"

// States of a pairing, as the poll reports them.
const (
	StatePending  = "pending"
	StateApproved = "approved"
	StateDenied   = "denied"
)

// StartRequest is the body of POST PathStart. Name becomes the token name
// ("hook @ <host>"), Host is shown to the owner next to the code.
type StartRequest struct {
	Name string `json:"name"`
	Host string `json:"host"`
	// RunnerName, when set, asks for a runner too: the same approval then
	// also pairs the machine as a runner under this name, so one
	// `iamhero login` sets up the hook, the relay and runs.
	RunnerName string `json:"runnerName,omitempty"`
}

// StartResponse tells the machine what to show and how to poll.
type StartResponse struct {
	// Code is what the owner types on the approval page (XXXX-XXXX).
	Code string `json:"code"`
	// Secret is only for the machine: it collects the token with it.
	Secret string `json:"secret"`
	// URL is the approval page.
	URL       string `json:"url"`
	ExpiresIn int    `json:"expiresIn"`
	Interval  int    `json:"interval"`
}

// PollRequest is the body of POST PathPoll.
type PollRequest struct {
	Secret string `json:"secret"`
}

// PollResponse is the pairing state; Token only on the approved answer, once.
type PollResponse struct {
	State string `json:"state"`
	Token string `json:"token,omitempty"`
	// Runner* are set on the approved answer when a runner was asked for
	// and created; RunnerError says why not (the hook token still came).
	RunnerToken string `json:"runnerToken,omitempty"`
	RunnerID    string `json:"runnerID,omitempty"`
	RunnerName  string `json:"runnerName,omitempty"`
	RunnerError string `json:"runnerError,omitempty"`
}
