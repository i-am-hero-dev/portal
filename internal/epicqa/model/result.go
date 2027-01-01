package model

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"iamhero.dev/pkg/gitsha"
)

// Kinds of a finding.
const (
	KindDefect = "defect" // the app breaks the contract
	KindGap    = "gap"    // the contract does not say
	KindBeyond = "beyond" // an idea outside of the contract
	KindNoise  = "noise"  // looked wrong and is not
)

// States of an open finding that was looked at again.
const (
	RecheckOpen   = "open"
	RecheckClosed = "closed"
)

const (
	maxFindings = 100
	maxSteps    = 100
	maxText     = 4000
	maxShort    = 300
)

var (
	kinds  = []string{KindDefect, KindGap, KindBeyond, KindNoise}
	caught = []string{"yes", "no", "unsure"}
	issue  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// Finding is one thing the walker saw.
type Finding struct {
	// Key names the finding over the rounds: epic, kind, contract line and issue.
	// iamhero makes it.
	Key  string `bson:"key"  json:"key,omitempty"`
	Kind string `bson:"kind" json:"kind"`
	Role string `bson:"role" json:"role"`
	Step string `bson:"step" json:"step"` // what the walker did
	Item string `bson:"item" json:"item"` // the contract line, the nearest one for a gap
	// Issue is a short stable name such as "empty-title-accepted": two defects under one
	// contract line stay two.
	Issue    string `bson:"issue"    json:"issue"`
	What     string `bson:"what"     json:"what"`
	Evidence string `bson:"evidence" json:"evidence"` // a response, or what the screenshot shows
	// Caught: the reviews of the single tasks would have caught it. yes, no or unsure.
	Caught string `bson:"caught" json:"caught"`
	// Question is what the owner has to decide about a gap, one decision, and Proposal the
	// short answer that the walker recommends. Only a gap has them.
	Question string `bson:"question,omitempty" json:"question,omitempty"`
	Proposal string `bson:"proposal,omitempty" json:"proposal,omitempty"`
	// Decided is the question whose answer of the owner settles this gap, "" while there is
	// none. iamhero finds it when a round starts.
	Decided string `bson:"decided,omitempty" json:"-"`
}

// Recheck is what became of an open finding.
type Recheck struct {
	Key      string `bson:"key"      json:"key"`
	State    string `bson:"state"    json:"state"`
	Evidence string `bson:"evidence" json:"evidence"`
}

// Walked is what the walker did as one role.
type Walked struct {
	Role  string   `bson:"role"  json:"role"`
	Steps []string `bson:"steps" json:"steps"`
}

// Result is what the runner posts for a round.
type Result struct {
	// NotRun says why the app was not walked, such as a role that could not sign in.
	// Then nothing else counts.
	NotRun string `json:"notRun,omitempty"`
	// Commit is what the app that was walked says it was built at.
	Commit   string    `json:"commit"`
	Walked   []Walked  `json:"walked"`
	Findings []Finding `json:"findings"`
	Rechecks []Recheck `json:"rechecks,omitempty"`
}

// Accept checks the result against the round and names its findings. The error is a plain
// sentence for the walker. Nothing of a result with a fault is taken. A walk of another
// build ends the round as stale, whatever else is wrong: it cannot be put right.
func (r *Round) Accept(res *Result) (*End, error) {
	if why := strings.TrimSpace(res.NotRun); why != "" {
		return &End{State: StateNotRun, Posted: true, Reason: cut(why, maxText)}, nil
	}
	switch built := strings.ToLower(strings.TrimSpace(res.Commit)); {
	case !gitsha.Full(built):
		return nil, fmt.Errorf("the commit must be the full id, 40 hex digits, that the app says it was built at, not %q", cut(res.Commit, 40))
	case built != r.SHA:
		return &End{State: StateStale, Built: built, Reason: "the app was built at " + built + " and the round is about " + r.SHA}, nil
	}
	if err := r.walked(res.Walked); err != nil {
		return nil, err
	}
	if len(res.Findings) > maxFindings {
		return nil, fmt.Errorf("more than %d findings", maxFindings)
	}
	end := &End{State: StatePassed, Posted: true, Walked: res.Walked, Rechecks: res.Rechecks}
	if err := r.recheck(res.Rechecks); err != nil {
		return nil, err
	}
	end.Carried = carried(r.Open, res.Rechecks)
	seen := map[string]bool{}
	for i, f := range res.Findings {
		if err := r.check(&f); err != nil {
			return nil, fmt.Errorf("finding %d: %w", i+1, err)
		}
		if seen[f.Key] {
			return nil, fmt.Errorf("finding %d: %s is named twice", i+1, f.Key)
		}
		seen[f.Key] = true
		end.Findings = append(end.Findings, f)
	}
	after := Round{Open: r.Open, Findings: end.Findings, Rechecks: end.Rechecks}
	if len(after.StillOpen()) > 0 {
		end.State = StateFound
	}
	return end, nil
}

// walked: something was done as every role of the round, and as no other.
func (r *Round) walked(all []Walked) error {
	seen := map[string]bool{}
	for _, w := range all {
		if !r.hasRole(w.Role) || seen[w.Role] {
			return fmt.Errorf("walked: %q is no role of the round, or is there twice", cut(w.Role, maxShort))
		}
		if len(w.Steps) == 0 || len(w.Steps) > maxSteps {
			return fmt.Errorf("walked: the role %s needs 1 to %d steps", w.Role, maxSteps)
		}
		for _, s := range w.Steps {
			if err := text("walked: a step", s); err != nil {
				return err
			}
		}
		seen[w.Role] = true
	}
	for _, role := range r.Roles {
		if !seen[role.Name] {
			return fmt.Errorf("nothing was walked as the role %s", role.Name)
		}
	}
	return nil
}

func (r *Round) hasRole(name string) bool {
	return slices.ContainsFunc(r.Roles, func(role Role) bool { return role.Name == name })
}

// Took reports whether the round ended with this very result.
func (r *Round) Took(res *Result) bool {
	end, err := r.Accept(res)
	return err == nil && r.Posted && end.State == r.State && end.Reason == r.Reason &&
		slices.Equal(end.Findings, r.Findings) && slices.Equal(end.Rechecks, r.Rechecks)
}

// recheck: every open finding has one answer, and nothing else has.
func (r *Round) recheck(all []Recheck) error {
	seen := map[string]bool{}
	for _, c := range all {
		open := r.open(c.Key)
		switch {
		case open == nil:
			return fmt.Errorf("%q is no open finding of the round before", cut(c.Key, maxShort))
		case seen[c.Key]:
			return fmt.Errorf("%s was checked again twice", c.Key)
		case c.State != RecheckOpen && c.State != RecheckClosed:
			return fmt.Errorf("%s: the state must be open or closed", c.Key)
		case c.State == RecheckClosed && open.Kind == KindGap && open.Decided == "":
			return fmt.Errorf("%s: the owner has not decided this gap, so it stays open", c.Key)
		}
		if err := text("evidence", c.Evidence); err != nil {
			return fmt.Errorf("%s: %w", c.Key, err)
		}
		seen[c.Key] = true
	}
	for i := range r.Open {
		if !seen[r.Open[i].Key] {
			return fmt.Errorf("%s was not checked again", r.Open[i].Key)
		}
	}
	return nil
}

// open is the open finding with the key, nil when there is none.
func (r *Round) open(key string) *Finding {
	for i := range r.Open {
		if r.Open[i].Key == key {
			return &r.Open[i]
		}
	}
	return nil
}

// check reads one new finding and gives it its key.
func (r *Round) check(f *Finding) error {
	switch {
	case !slices.Contains(kinds, f.Kind):
		return fmt.Errorf("the kind must be one of %s", strings.Join(kinds, ", "))
	case !r.hasRole(f.Role):
		return fmt.Errorf("%q is no role of the round", cut(f.Role, maxShort))
	case !r.Contract.Has(f.Item):
		return fmt.Errorf("%q is no line of the contract", cut(f.Item, maxShort))
	case !slices.Contains(caught, f.Caught):
		return fmt.Errorf("caught must be one of %s", strings.Join(caught, ", "))
	case len(f.Issue) > 60 || !issue.MatchString(f.Issue):
		return fmt.Errorf("the issue must be a short name in lower case with dashes, such as empty-title-accepted")
	}
	for _, t := range [][2]string{{"step", f.Step}, {"what", f.What}, {"evidence", f.Evidence}} {
		if err := text(t[0], t[1]); err != nil {
			return err
		}
	}
	if err := f.ask(); err != nil {
		return err
	}
	f.Key = strings.Join([]string{r.EpicKey, f.Kind, f.Item, f.Issue}, "/")
	if r.open(f.Key) != nil {
		return fmt.Errorf("%s is open already: answer it among the rechecks", f.Key)
	}
	if r.Again() && f.Kind != KindDefect {
		return fmt.Errorf("a later round looks for regressions: it takes no new %s", f.Kind)
	}
	return nil
}

func text(name, s string) error { return within(name, s, maxText) }

func within(name, s string, most int) error {
	if n := utf8.RuneCountInString(strings.TrimSpace(s)); n == 0 || n > most {
		return fmt.Errorf("%s needs 1 to %d characters", name, most)
	}
	return nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
