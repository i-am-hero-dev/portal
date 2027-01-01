package model

import "fmt"

// PullRef is a pull request by its repo: a task can have the same number in two.
type PullRef struct {
	Repo   string `bson:"repo"   json:"repo"`
	Number int    `bson:"number" json:"number"`
	// Head is the commit that was found ready to be merged.
	Head string `bson:"head,omitempty" json:"head,omitempty"`
}

func (p *PullRef) String() string { return fmt.Sprintf("#%d of %s", p.Number, p.Repo) }
