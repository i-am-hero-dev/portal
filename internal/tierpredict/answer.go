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
	maxParts       = 4
	maxTitleRunes  = 60
	maxCoverRunes  = 100
	maxReasonRunes = 200
)

// answerError is a refused model answer: msg is fit to show the model on a
// retry and echoes what it wrote, so it never goes to a log; kind is a fixed
// word that does.
type answerError struct{ kind, msg string }

func (e *answerError) Error() string { return e.msg }

func refuse(kind, format string, args ...any) error {
	return &answerError{kind: kind, msg: fmt.Sprintf(format, args...)}
}

// refusalKind names why an answer was refused, from a fixed list, for logs.
func refusalKind(err error) string {
	var ae *answerError
	if errors.As(err, &ae) {
		return ae.kind
	}
	return "other"
}

var partID = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

// Answer is a validated model answer: Tier, or Parts for a mixed task. A mixed
// answer gets its Tier from code (see resolveMixed) before it is recorded.
type Answer struct {
	Tier   string
	Parts  []Part
	Reason string
	// Resolution says how a mixed answer became its Tier: ResolvedStrictest,
	// ResolvedNoCover or ResolvedPartNotInSet. Empty for a single-tier answer.
	Resolution string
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
// answer, a split with fewer than 2 or more than 4 parts, or an unknown tier
// in a part are all refused: the model never gets to invent a name, and code is
// what decides.
func ParseAnswer(reply string, set tasktier.Set) (*Answer, error) {
	a, err := readAnswer(reply, set)
	if err == nil && a.Reason == "" {
		return nil, refuse("no_reason", `"reason" is required: one sentence on why`)
	}
	return a, err
}

func readAnswer(reply string, set tasktier.Set) (*Answer, error) {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end < start {
		return nil, refuse("not_json", "the answer is not a JSON object")
	}
	var raw rawAnswer
	if err := json.Unmarshal([]byte(reply[start:end+1]), &raw); err != nil {
		return nil, refuse("invalid_json", "the answer is not valid JSON: %v", err)
	}
	reason := clip(strings.TrimSpace(raw.Reason), maxReasonRunes)
	switch {
	case raw.Tier != nil && raw.Split != nil:
		return nil, refuse("tier_and_split", `give either "tier" or "split", not both`)
	case raw.Tier != nil:
		name := strings.TrimSpace(*raw.Tier)
		t, ok := set.Find(name)
		if !ok {
			return nil, refuse("unknown_tier", "tier %q is not one of: %s", name, strings.Join(set.Names(), ", "))
		}
		if t.Split {
			return nil, refuse("split_tier_single", `tier %q is for work that must be split: answer with "split" instead`, name)
		}
		return &Answer{Tier: name, Reason: reason}, nil
	case raw.Split != nil:
		// The parts are only shown as information, and the prompt asks for no
		// "covers" or "after": a model that adds them is not refused for it,
		// the fields are dropped so the answer stays short and unambiguous.
		for i := range raw.Split {
			raw.Split[i].Covers, raw.Split[i].After = "", nil
		}
		parts, err := checkParts(raw.Split, set)
		if err != nil {
			return nil, err
		}
		return &Answer{Parts: parts, Reason: reason}, nil
	}
	return nil, refuse("neither", `the answer has neither "tier" nor "split"`)
}

// checkParts validates a split and returns it cleaned.
func checkParts(in []Part, set tasktier.Set) ([]Part, error) {
	if len(in) < minParts || len(in) > maxParts {
		return nil, refuse("part_count", "a split has %d to %d parts, not %d", minParts, maxParts, len(in))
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
			return nil, refuse("bad_part_id", "part id %q must be 1 to 8 lowercase letters or digits", p.ID)
		case ids[p.ID]:
			return nil, refuse("duplicate_part_id", "part id %q is used twice", p.ID)
		case p.Title == "":
			return nil, refuse("no_part_title", "part %q has no title", p.ID)
		}
		t, ok := set.Find(p.Tier)
		if !ok {
			return nil, refuse("part_unknown_tier", "part %q: tier %q is not one of: %s", p.ID, p.Tier, strings.Join(set.Names(), ", "))
		}
		if t.Split {
			return nil, refuse("part_split_tier", "part %q: tier %q needs a split itself; split into parts that each fit one tier", p.ID, p.Tier)
		}
		ids[p.ID] = true
		out = append(out, p)
	}
	return out, nil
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
