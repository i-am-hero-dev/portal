package tierpredict

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"iamhero.dev/internal/tasktier"
)

// Limits of a split and of the text kept from the model.
const (
	minParts       = 2
	maxParts       = 8
	maxTitleRunes  = 80
	maxCoverRunes  = 100
	maxReasonRunes = 300
)

var partID = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

// Answer is a validated model answer: exactly one of Tier and Parts is set.
type Answer struct {
	Tier   string
	Parts  []Part
	Reason string
}

// rawAnswer is the JSON as the model writes it; nothing in it is trusted.
type rawAnswer struct {
	Tier   *string `json:"tier"`
	Split  []Part  `json:"split"`
	Reason string  `json:"reason"`
}

// ParseAnswer reads and validates the model's reply against the set in force.
// Any problem is an error whose text is fit to show the model on a retry.
// A tier name outside the set, a tier that asks for a split given as a single
// answer, a split with fewer than 2 or more than 8 parts, an unknown tier or
// id in a part, or dependencies that form a cycle are all refused: the model
// never gets to invent a name, and code is what decides.
func ParseAnswer(reply string, set tasktier.Set) (*Answer, error) {
	a, err := readAnswer(reply, set)
	if err == nil && a.Reason == "" {
		return nil, errors.New(`"reason" is required: one sentence on why`)
	}
	return a, err
}

func readAnswer(reply string, set tasktier.Set) (*Answer, error) {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end < start {
		return nil, errors.New("the answer is not a JSON object")
	}
	var raw rawAnswer
	if err := json.Unmarshal([]byte(reply[start:end+1]), &raw); err != nil {
		return nil, fmt.Errorf("the answer is not valid JSON: %w", err)
	}
	reason := clip(strings.TrimSpace(raw.Reason), maxReasonRunes)
	switch {
	case raw.Tier != nil && raw.Split != nil:
		return nil, errors.New(`give either "tier" or "split", not both`)
	case raw.Tier != nil:
		name := strings.TrimSpace(*raw.Tier)
		t, ok := set.Find(name)
		if !ok {
			return nil, fmt.Errorf("tier %q is not one of: %s", name, strings.Join(set.Names(), ", "))
		}
		if t.Split {
			return nil, fmt.Errorf(`tier %q is for work that must be split: answer with "split" instead`, name)
		}
		return &Answer{Tier: name, Reason: reason}, nil
	case raw.Split != nil:
		parts, err := checkParts(raw.Split, set)
		if err != nil {
			return nil, err
		}
		// The owner is shown the whole proposal and accepting creates all of
		// it, so one that does not fit the question is refused, not cut.
		if n := utf8.RuneCountInString(recommendation(parts)); n > recLimit {
			return nil, fmt.Errorf("the split is too long to show (%d characters, at most %d): shorten the titles and covers", n, recLimit)
		}
		return &Answer{Parts: parts, Reason: reason}, nil
	}
	return nil, errors.New(`the answer has neither "tier" nor "split"`)
}

// checkParts validates a split and returns it cleaned.
func checkParts(in []Part, set tasktier.Set) ([]Part, error) {
	if len(in) < minParts || len(in) > maxParts {
		return nil, fmt.Errorf("a split has %d to %d parts, not %d", minParts, maxParts, len(in))
	}
	ids := map[string]bool{}
	out := make([]Part, 0, len(in))
	for _, p := range in {
		p.ID = strings.TrimSpace(p.ID)
		p.Title = clip(strings.TrimSpace(p.Title), maxTitleRunes)
		p.Covers = clip(strings.TrimSpace(p.Covers), maxCoverRunes)
		p.Tier = strings.TrimSpace(p.Tier)
		switch {
		case !partID.MatchString(p.ID):
			return nil, fmt.Errorf("part id %q must be 1 to 8 lowercase letters or digits", p.ID)
		case ids[p.ID]:
			return nil, fmt.Errorf("part id %q is used twice", p.ID)
		case p.Title == "":
			return nil, fmt.Errorf("part %q has no title", p.ID)
		}
		t, ok := set.Find(p.Tier)
		if !ok {
			return nil, fmt.Errorf("part %q: tier %q is not one of: %s", p.ID, p.Tier, strings.Join(set.Names(), ", "))
		}
		if t.Split {
			return nil, fmt.Errorf("part %q: tier %q needs a split itself; split into parts that each fit one tier", p.ID, p.Tier)
		}
		ids[p.ID] = true
		out = append(out, p)
	}
	for _, p := range out {
		seen := map[string]bool{}
		for _, a := range p.After {
			if !ids[a] || a == p.ID {
				return nil, fmt.Errorf("part %q waits for %q, which is not another part", p.ID, a)
			}
			if seen[a] {
				return nil, fmt.Errorf("part %q lists %q twice in after", p.ID, a)
			}
			seen[a] = true
		}
	}
	if _, err := Order(out); err != nil {
		return nil, err
	}
	return out, nil
}

// Order returns the parts so that each comes after the parts it waits for, or
// an error when the dependencies form a cycle. It is also the order the
// subtasks are created in, so a dependency always points at an existing task.
func Order(parts []Part) ([]Part, error) {
	done := map[string]bool{}
	out := make([]Part, 0, len(parts))
	for len(out) < len(parts) {
		progressed := false
		for _, p := range parts {
			if done[p.ID] || !allDone(p.After, done) {
				continue
			}
			done[p.ID] = true
			out = append(out, p)
			progressed = true
		}
		if !progressed {
			return nil, errors.New("the parts wait for each other in a cycle")
		}
	}
	return out, nil
}

func allDone(ids []string, done map[string]bool) bool {
	for _, id := range ids {
		if !done[id] {
			return false
		}
	}
	return true
}

// clip cuts s to n runes at a word boundary when there is one, and marks the cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	cut := string([]rune(s)[:n])
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.") + "…"
}
