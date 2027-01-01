package model

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ScenarioRevs names what a page showed of the scenarios of a task: the revisions of the agent's
// answers, of the scenario texts and of the machine checks. A verdict of the owner is about
// exactly that, so it is stored only while the task still has all three.
type ScenarioRevs struct {
	Answers, Scenarios, Checks int
	// Heads are the heads of the open pull requests that the page showed, as HeadsText. The
	// task does not have them: only a verdict on a @ci scenario is about them.
	Heads string
}

// HeadsUnknown is Heads of a page that could not read them. It equals no HeadsText.
const HeadsUnknown = "unknown"

// HeadsText is a list of HeadKey as one text, the same for every order of the list.
func HeadsText(heads []string) string {
	return strings.Join(slices.Sorted(slices.Values(heads)), " ")
}

// ScenarioRevs is what a page drawn from t shows, without the heads.
func (t *Task) ScenarioRevs() ScenarioRevs {
	return ScenarioRevs{Answers: t.AnswersRev, Scenarios: t.ScenarioRev, Checks: t.ChecksRev}
}

// String is the form ParseScenarioRevs reads, such as "3.1.0" or "3.1.0 alice/portal@1a2b".
func (s ScenarioRevs) String() string {
	text := fmt.Sprintf("%d.%d.%d", s.Answers, s.Scenarios, s.Checks)
	if s.Heads != "" {
		text += " " + s.Heads
	}
	return text
}

// ParseScenarioRevs reads String back; false for anything else.
func ParseScenarioRevs(text string) (ScenarioRevs, bool) {
	revs, heads, _ := strings.Cut(text, " ")
	parts := strings.Split(revs, ".")
	if len(parts) != 3 {
		return ScenarioRevs{}, false
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			return ScenarioRevs{}, false
		}
		n[i] = v
	}
	s := ScenarioRevs{Answers: n[0], Scenarios: n[1], Checks: n[2], Heads: heads}
	return s, s.String() == text
}
