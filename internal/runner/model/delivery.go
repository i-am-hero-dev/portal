package model

import "time"

// Delivery is how one repo's branch of a run left the machine:
// a pull request (who opened it and where), or why it could not.
type Delivery struct {
	Repo   string `bson:"repo"             json:"repo"`
	Branch string `bson:"branch"           json:"branch"`
	// By is "gh:<login>" (the runner's gh user) or "app:iamhero".
	By       string `bson:"by,omitempty"     json:"by,omitempty"`
	PRURL    string `bson:"prURL,omitempty"  json:"prURL,omitempty"`
	PRNumber int    `bson:"prNumber,omitempty" json:"prNumber,omitempty"`
	// NeedsPR is set when no way worked: the reason, shown on the task
	// until a pull request for the branch appears.
	NeedsPR string    `bson:"needsPR,omitempty" json:"needsPR,omitempty"`
	At      time.Time `bson:"at"               json:"at"`
}
