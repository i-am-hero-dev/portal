package model

import (
	"maps"
	"reflect"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OwnDefaults is what each member of a shared tenant sets for themselves in a
// project's run defaults: their machine and what a run may do on it without
// asking them, and whether others may act through their GitHub connection.
// RunDefault says what the fields mean; its own values of them are those of
// the person whose tenant it is.
type OwnDefaults struct {
	RunnerID      *bson.ObjectID `bson:"runnerID,omitempty"`
	ApprovalRules []string       `bson:"approvalRules,omitempty"`
	Danger        bool           `bson:"danger,omitempty"`
	LendRepos     []string       `bson:"lendRepos,omitempty"`
}

func (o OwnDefaults) empty() bool {
	return o.RunnerID == nil && len(o.ApprovalRules) == 0 && !o.Danger && len(o.LendRepos) == 0
}

func (d *RunDefault) own() OwnDefaults {
	return OwnDefaults{RunnerID: d.RunnerID, ApprovalRules: d.ApprovalRules, Danger: d.Danger, LendRepos: d.LendRepos}
}

func (d *RunDefault) setOwn(o OwnDefaults) {
	d.RunnerID, d.ApprovalRules, d.Danger, d.LendRepos = o.RunnerID, o.ApprovalRules, o.Danger, o.LendRepos
}

func (d *RunDefault) isOther(person string) bool { return person != "" && person != d.TenantID }

// For returns a copy with person's own part; the other members' are left out.
func (d *RunDefault) For(person string) *RunDefault {
	out := *d
	out.Members = nil
	if d.isOther(person) {
		out.setOwn(d.Members[person])
	}
	return &out
}

// StoredBy returns the row to store when person saves d over old: d's own part
// is filed as theirs, and everybody else's is taken from old.
func (d *RunDefault) StoredBy(person string, old *RunDefault) *RunDefault {
	out := *d
	out.Members = maps.Clone(old.Members)
	if !d.isOther(person) {
		return &out
	}
	out.setOwn(old.own())
	delete(out.Members, person)
	if mine := d.own(); !mine.empty() {
		if out.Members == nil {
			out.Members = map[string]OwnDefaults{}
		}
		out.Members[person] = mine
	}
	return &out
}

// WithoutLent returns a copy in which nobody opens repo to the other members,
// or nil when nobody does now.
func (d *RunDefault) WithoutLent(repo string) *RunDefault {
	found := false
	drop := func(repos []string) []string {
		var rest []string
		for _, r := range repos {
			if r == repo {
				found = true
				continue
			}
			rest = append(rest, r)
		}
		return rest
	}
	out := *d
	out.LendRepos = drop(d.LendRepos)
	out.Members = maps.Clone(d.Members)
	for person, o := range out.Members {
		o.LendRepos = drop(o.LendRepos)
		out.Members[person] = o
		if o.empty() {
			delete(out.Members, person)
		}
	}
	if !found {
		return nil
	}
	return &out
}

// Empty reports whether the row sets nothing, for anybody.
func (d *RunDefault) Empty() bool {
	rest := *d
	rest.TenantID, rest.ProjectID, rest.ProjectKey, rest.Rev = "", bson.NilObjectID, "", bson.NilObjectID
	if len(rest.Members) == 0 {
		rest.Members = nil
	}
	if len(rest.RequiredChecks) == 0 {
		rest.RequiredChecks = nil
	}
	if len(rest.LendRepos) == 0 {
		rest.LendRepos = nil
	}
	if len(rest.ApprovalRules) == 0 {
		rest.ApprovalRules = nil
	}
	return reflect.ValueOf(rest).IsZero()
}
