package model

import (
	"slices"
	"strings"
	"time"
)

// maxOpened bounds the pull requests kept per task, the newest kept.
const maxOpened = 50

// OpenedPR is a pull request that iamhero itself opened for the task when a session
// asked for it. Only iamhero writes these, so one is proof that the pull request
// is no hand-made one that happens to have the task's branch.
type OpenedPR struct {
	Repo   string `bson:"repo"` // owner/name in small letters
	Number int    `bson:"number"`
	URL    string `bson:"url"`
	// By is the actor that asked for it, the holder of the claim at that time.
	By string    `bson:"by"`
	At time.Time `bson:"at"`
}

// AddOpened keeps p. It reports whether the record changed: a pull request is
// kept once, with whoever opened it first.
func (d *Delivery) AddOpened(p *OpenedPR) bool {
	if slices.ContainsFunc(d.Opened, func(o OpenedPR) bool { return o.Number == p.Number && strings.EqualFold(o.Repo, p.Repo) }) {
		return false
	}
	d.Opened = append(d.Opened, *p)
	d.Opened = d.Opened[max(0, len(d.Opened)-maxOpened):]
	return true
}
