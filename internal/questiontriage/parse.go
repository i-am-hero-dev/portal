package questiontriage

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/promptfence"
)

// maxReasonRunes bounds the reason kept from the model.
const maxReasonRunes = 500

// answer is the JSON as the model writes it; nothing in it is trusted.
type answer struct {
	Decision    string `json:"decision"`
	OwnerOnly   *bool  `json:"owner_only"`
	DuplicateOf string `json:"duplicate_of"`
	Reason      string `json:"reason"`
}

// Parse reads the model's reply. Code decides what may go back to the agent: a
// question marked owner_only never does, whatever the decision says, and a
// duplicate must name one of the questions the model was shown. The one
// exception: a repeated owner's question is a duplicate, for the owner has it
// already.
func Parse(reply string, cands []candidate) (*taskmodel.QuestionTriage, error) {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end < start {
		return nil, errors.New("not a JSON object")
	}
	var a answer
	if err := json.Unmarshal([]byte(reply[start:end+1]), &a); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	reason := clip(promptfence.OneLine(a.Reason), maxReasonRunes)
	if reason == "" {
		return nil, errors.New("no reason")
	}
	if a.OwnerOnly == nil {
		return nil, errors.New("owner_only is missing")
	}
	out := &taskmodel.QuestionTriage{State: taskmodel.TriageReturned, Reason: reason}
	switch a.Decision {
	case "duplicate":
		for i := range cands {
			if candidateID(i) == strings.TrimSpace(a.DuplicateOf) {
				// The list ids mean nothing to the agent.
				name := cands[i].taskKey + " " + cands[i].qid
				out.Reason = regexp.MustCompile(`\b`+candidateID(i)+`\b`).ReplaceAllLiteralString(reason, name)
				out.Decision, out.DuplicateTask, out.DuplicateID = taskmodel.TriageDuplicate, cands[i].taskKey, cands[i].qid
				return out, nil
			}
		}
		return nil, fmt.Errorf("duplicate_of %q is not in the list", clip(a.DuplicateOf, 20))
	case "self":
		if !*a.OwnerOnly {
			out.Decision = taskmodel.TriageSelf
			return out, nil
		}
	case "owner":
	default:
		return nil, fmt.Errorf("unknown decision %q", clip(a.Decision, 20))
	}
	out.State, out.Decision = taskmodel.TriageOwner, taskmodel.TriageNeedsOwner
	return out, nil
}
