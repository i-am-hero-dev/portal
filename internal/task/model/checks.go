package model

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

var errChecksURL = errx.Validation("the url of a checks link is the key of the task it checks, e.g. DEMO-12")

// ChecksKey is the stored Link.Key of a checks link to this task. It holds the
// id and has a prefix no link URL can have, so "which tasks check this one" is
// one lookup on the index of shared links and matches nothing else.
func ChecksKey(target bson.ObjectID) string { return checksPrefix + target.Hex() }

const checksPrefix = "task:"

// Checked returns the checks links of the task: what it verifies.
func (t *Task) Checked() []Link {
	return slices.DeleteFunc(slices.Clone(t.Links), func(l Link) bool { return l.Kind != LinkChecks })
}

// CheckedIDs returns the ids of the tasks this one verifies.
func (t *Task) CheckedIDs() []bson.ObjectID {
	var out []bson.ObjectID
	for _, l := range t.Checked() {
		if id, err := bson.ObjectIDFromHex(strings.TrimPrefix(l.Key, checksPrefix)); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// CheckedScenarios returns the ids of the scenarios of the task that this one checks. A
// link that names none covers none: it does not say what it stands for.
func (t *Task) CheckedScenarios(of bson.ObjectID) []string {
	var out []string
	for _, l := range t.Checked() {
		if l.Key == ChecksKey(of) {
			out = append(out, l.Scenarios...)
		}
	}
	return out
}

var scenarioID = regexp.MustCompile(`^S[1-9][0-9]{0,5}$`)

// cleanScenarios puts the ids of a checks link in one form, each once.
func cleanScenarios(in []string) ([]string, error) {
	var out []string
	for _, id := range in {
		if id = strings.ToUpper(strings.TrimSpace(id)); !scenarioID.MatchString(id) {
			return nil, errx.Validation("scenarios of a checks link are the ids of scenarios of the checked task, e.g. S2")
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// WakeAt is the moment people and sessions are told that the task can go on:
// the defer date of an open task that verifies another one. Nil for any other
// task, also for a parked one: it waits for a decision and not for a date.
func (t *Task) WakeAt() *time.Time {
	if t.DeferUntil == nil || t.DeletedAt != nil || IsClosed(t.Status) || t.Status == StatusSomeday || len(t.CheckedIDs()) == 0 {
		return nil
	}
	return t.DeferUntil
}
