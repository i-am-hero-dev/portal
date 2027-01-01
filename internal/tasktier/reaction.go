package tasktier

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Reaction is one extra review that a change of a tier asks for. A hand-over
// starts the check and security reviews, and asks a running Codex session for a
// codex one (package reaction).
type Reaction struct {
	// Review is who looks: one of the Review constants.
	Review string `json:"review" bson:"review" yaml:"review"`
	// Holds is what waits for the review's ok: one of the Holds constants.
	// A file may leave it out, which means HoldsNone.
	Holds string `json:"holds" bson:"holds" yaml:"holds"`
}

// Kinds of review.
const (
	ReviewCheck    = "check"    // another model reads the change: Codex the work of Claude, else a Claude run
	ReviewSecurity = "security" // the same, looking for security problems
	ReviewCodex    = "codex"    // a Codex session, hosted on the owner's runner or open
)

// What a reaction may hold.
const (
	HoldsNone  = "none" // advisory
	HoldsMerge = "merge"
	HoldsClose = "close"
	HoldsBoth  = "both"
)

// MaxReactions is how many reactions one tier may have.
const MaxReactions = 8

const keyReactions = "reactions"

var (
	reviewKinds = []string{ReviewCheck, ReviewSecurity, ReviewCodex}
	holdKinds   = []string{HoldsNone, HoldsMerge, HoldsClose, HoldsBoth}
)

// reactionPos is where the two values of a reaction were written.
type reactionPos struct{ review, holds int }

// parseReactions reads the reactions list of a tier. Which values are allowed
// is checked later, with the other rules of a set.
func parseReactions(n *yaml.Node, issues *[]Issue) (out []Reaction, lines []reactionPos) {
	if n.Kind != yaml.SequenceNode {
		*issues = append(*issues, Issue{Line: n.Line, Key: keyReactions, Message: "must be a list"})
		return nil, nil
	}
	for _, item := range n.Content {
		if item.Kind != yaml.MappingNode {
			*issues = append(*issues, Issue{Line: item.Line, Key: keyReactions, Message: "each reaction must be a mapping with a review"})
			continue
		}
		r, p, hasReview := Reaction{Holds: HoldsNone}, reactionPos{review: item.Line, holds: item.Line}, false
		forPairs(item, issues, func(key string, k, v *yaml.Node) {
			switch key {
			case "review":
				hasReview, p.review = true, v.Line
				r.Review = scalar(v, key, issues)
			case "holds":
				p.holds = v.Line
				r.Holds = scalar(v, key, issues)
			default:
				*issues = append(*issues, Issue{Line: k.Line, Key: key, Message: "unknown key in a reaction (allowed: review, holds)"})
			}
		})
		if !hasReview {
			*issues = append(*issues, Issue{Line: item.Line, Key: "review", Message: "missing review"})
		}
		out, lines = append(out, r), append(lines, p)
	}
	return out, lines
}

// checkReactions is the rule list for the reactions of one tier. An issue
// without a line of its own gets the line of the tier's name.
func checkReactions(rs []Reaction, p pos) []Issue {
	var out []Issue
	for i, r := range rs {
		at := reactionPos{review: p.name, holds: p.name}
		if i < len(p.reactions) {
			at = p.reactions[i]
		}
		if i == MaxReactions {
			return append(out, Issue{Line: at.review, Key: keyReactions, Message: fmt.Sprintf("a tier can have at most %d reactions", MaxReactions)})
		}
		if !slices.Contains(reviewKinds, r.Review) {
			out = append(out, Issue{Line: at.review, Key: "review", Message: notOneOf(r.Review, reviewKinds)})
		}
		if !slices.Contains(holdKinds, r.Holds) {
			out = append(out, Issue{Line: at.holds, Key: "holds", Message: notOneOf(r.Holds, holdKinds)})
		}
	}
	return out
}

func notOneOf(got string, allowed []string) string {
	return `"` + got + `" is not allowed (one of: ` + strings.Join(allowed, ", ") + ")"
}
