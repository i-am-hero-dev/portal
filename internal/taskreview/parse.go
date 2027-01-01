package taskreview

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	taskmodel "iamhero.dev/internal/task/model"
)

// Limits of the text kept from the model.
const (
	maxReasonRunes = 600
	maxTitleRunes  = 200
	maxDescRunes   = 8000
)

// rawVerdict is the JSON as the model writes it; nothing in it is trusted.
type rawVerdict struct {
	Verdict     string `json:"verdict"`
	Reason      string `json:"reason"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// verdictStates maps the words the model may use to the stored states.
var verdictStates = map[string]string{
	"fits":    taskmodel.PRDReviewFits,
	"partly":  taskmodel.PRDReviewPartly,
	"not_now": taskmodel.PRDReviewNotNow,
	"against": taskmodel.PRDReviewAgainst,
}

// ParseVerdict reads and validates the model's reply. Any problem is an error
// whose text is fit to show the model on a retry. Code decides what is valid:
// the model cannot invent a verdict, skip the reason, or answer "partly"
// without a new scope.
func ParseVerdict(reply string) (*Verdict, error) {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end < start {
		return nil, errors.New("the answer is not a JSON object")
	}
	var raw rawVerdict
	if err := json.Unmarshal([]byte(reply[start:end+1]), &raw); err != nil {
		return nil, fmt.Errorf("the answer is not valid JSON: %w", err)
	}
	state, ok := verdictStates[strings.TrimSpace(raw.Verdict)]
	if !ok {
		return nil, fmt.Errorf(`"verdict" must be one of fits, partly, not_now, against, not %q`, raw.Verdict)
	}
	v := &Verdict{State: state, Reason: clip(strings.TrimSpace(raw.Reason), maxReasonRunes)}
	if v.Reason == "" {
		return nil, errors.New(`"reason" is required: say why in one or two sentences`)
	}
	if state == taskmodel.PRDReviewPartly {
		v.Title = clip(strings.TrimSpace(raw.Title), maxTitleRunes)
		v.Description = clip(strings.TrimSpace(raw.Description), maxDescRunes)
		if v.Description == "" {
			return nil, errors.New(`a "partly" verdict needs "description": the rewritten scope of the task`)
		}
	}
	return v, nil
}

// clip cuts s to at most n runes.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
