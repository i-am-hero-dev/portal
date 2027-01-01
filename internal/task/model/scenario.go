// Package model — scenario.go: acceptance scenarios on a task (HERO-139).
package model

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// A scenario is an acceptance check the task's author writes up front, in
// Gherkin (Scenario / Given / When / Then), so the implementer reports
// against it (HERO-140) and cannot quietly change it. One validation tag
// says how it is checked (owner's table in HERO-138):
//
//	@test     pasted test output; optional `test: <name>` that must appear in it
//	@command  command output; optional `expect: "<text>"`
//	@ui       screenshots, the owner judges
//	@prod     iamhero runs `GET <https url>` with `expect status <n>` and/or
//	          `expect body contains "<text>"` itself (HERO-145)
//	@ci       a GitHub check run, `check: <name>` (HERO-144)
//	@manual   free text or a link, the owner judges (the default)
//
// One more tag, TagDecided, is iamhero's own.
type Scenario struct {
	// ID is "S1", "S2"… unique within the task and never reused, so a
	// report that names a scenario keeps pointing at the same one.
	ID   string `bson:"id"   json:"id"`
	Text string `bson:"text" json:"text"` // as written
	// Tag is the validation tag without "@", from the text.
	Tag string `bson:"tag"        json:"tag"`
	// Question is the question whose answer a decided scenario is (TagDecided).
	Question   string    `bson:"question,omitempty" json:"question,omitempty"`
	AuthorID   string    `bson:"authorID"   json:"authorID"`
	AuthorName string    `bson:"authorName" json:"authorName"`
	CreatedAt  time.Time `bson:"createdAt"  json:"createdAt"`
	UpdatedAt  time.Time `bson:"updatedAt"  json:"updatedAt"`
	// AddedDuringWork marks a scenario the very session holding the task's
	// claim added while it worked. That session may add checks
	// but could pad the score with easy ones it then passes, so such a
	// scenario does not count in the score until the owner accepts its
	// answer; an owner's edit of it clears the mark (the owner made it theirs).
	AddedDuringWork bool `bson:"addedDuringWork,omitempty" json:"addedDuringWork,omitempty"`
}

// Scenario limits.
const (
	MaxScenarios       = 20
	MaxScenarioChars   = 2000
	MaxScenarioHistory = 50
)

// ScenarioTags are the validation tags; manual is the default.
var ScenarioTags = []string{"test", "command", "ui", "prod", "ci", "manual"}

// ScenarioChange is one add, edit or remove, with the text before and after.
type ScenarioChange struct {
	ID     string `bson:"id"     json:"id"`
	Action string `bson:"action" json:"action"` // added, edited, removed
	Before string `bson:"before,omitempty" json:"before,omitempty"`
	After  string `bson:"after,omitempty"  json:"after,omitempty"`
	By     string `bson:"by"     json:"by"`
	// ByID is the person who did it, empty for an agent, the system and older entries; it only
	// names them to other readers.
	ByID string    `bson:"byID,omitempty" json:"byID,omitempty"`
	At   time.Time `bson:"at"     json:"at"`
	// Question is the one whose answer put a decided scenario in, or took it out.
	// Empty when a person removed it.
	Question string `bson:"question,omitempty" json:"question,omitempty"`
	// Review: a verdict brought it, as the test of one of its findings.
	Review bool `bson:"review,omitempty" json:"review,omitempty"`
}

// Scenario change actions.
const (
	ScenarioAdded   = "added"
	ScenarioEdited  = "edited"
	ScenarioRemoved = "removed"
	// The owner's verdicts are logged too (HERO-142); After holds the note.
	ScenarioAcceptedLog = "accepted"
	ScenarioRejectedLog = "rejected"
)

var (
	scenarioLineRe = regexp.MustCompile(`^Scenario:\s*\S`)
	thenRe         = regexp.MustCompile(`^Then\s+\S`)
	tagWordRe      = regexp.MustCompile(`^@([a-z]+)$`)
	getRe          = regexp.MustCompile(`^GET\s+(\S+)$`)
	statusRe       = regexp.MustCompile(`^expect status [1-5][0-9]{2}$`)
	bodyRe         = regexp.MustCompile(`^expect body contains "[^"]+"$`)
	expectRe       = regexp.MustCompile(`^expect: "[^"]+"$`)
	checkRe        = regexp.MustCompile(`^check:\s*\S`)
	testRe         = regexp.MustCompile(`^test:\s*\S`)
	keywordRe      = regexp.MustCompile(`^(Given|When|Then|And|But)\s+`)
)

// ParsedScenario is what ParseScenario found: the tag and, for @prod, the URL
// (the caller checks it resolves to a public address).
type ParsedScenario struct {
	Tag string
	URL string
}

// ParseScenario validates a scenario's text: at most one validation tag (on
// lines starting with "@", before "Scenario:"), a "Scenario:" line, at least
// one "Then", and the lines its tag needs. The text itself is stored as
// written; this only refuses what cannot be checked later.
func ParseScenario(text string) (ParsedScenario, error) {
	var p ParsedScenario
	if strings.TrimSpace(text) == "" {
		return p, fmt.Errorf("a scenario is empty")
	}
	if len([]rune(text)) > MaxScenarioChars {
		return p, fmt.Errorf("a scenario is longer than %d characters", MaxScenarioChars)
	}
	var scenario, then, get, expectHTTP, check bool
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "@") && !scenario:
			for _, w := range strings.Fields(line) {
				if w == "@"+TagDecided {
					return p, fmt.Errorf("@%s is written by iamhero when the owner answers a question: record a decision with ask_owner", TagDecided)
				}
				m := tagWordRe.FindStringSubmatch(w)
				if m == nil || !isScenarioTag(m[1]) {
					return p, fmt.Errorf("unknown tag %q: use one of @%s", w, strings.Join(ScenarioTags, ", @"))
				}
				if p.Tag != "" && p.Tag != m[1] {
					return p, fmt.Errorf("one validation tag per scenario: @%s and @%s", p.Tag, m[1])
				}
				p.Tag = m[1]
			}
		case scenarioLineRe.MatchString(line):
			if scenario {
				return p, fmt.Errorf("one Scenario per entry: add the next one separately")
			}
			scenario = true
			continue
		}
		then = then || thenRe.MatchString(line)
		// The check lines may follow a Gherkin keyword: "Then GET …",
		// "And expect status 200".
		body := keywordRe.ReplaceAllString(line, "")
		switch {
		case getRe.MatchString(body):
			get, p.URL = true, getRe.FindStringSubmatch(body)[1]
		case statusRe.MatchString(body), bodyRe.MatchString(body):
			expectHTTP = true
		case checkRe.MatchString(body):
			check = true
		case strings.HasPrefix(body, "expect:") && !expectRe.MatchString(body):
			return p, fmt.Errorf(`write the expected text as expect: "<text>"`)
		case strings.HasPrefix(body, "test:") && !testRe.MatchString(body):
			return p, fmt.Errorf("test: needs a test name")
		}
	}
	if p.Tag == "" {
		p.Tag = "manual"
	}
	switch {
	case !scenario:
		return p, fmt.Errorf(`a scenario needs a "Scenario: <name>" line`)
	case !then:
		return p, fmt.Errorf(`a scenario needs at least one "Then" line`)
	case p.Tag == "prod" && (!get || !expectHTTP):
		return p, fmt.Errorf(`a @prod scenario needs "GET https://…" and "expect status <code>" or "expect body contains \"<text>\""`)
	case p.Tag == "prod" && !strings.HasPrefix(p.URL, "https://"):
		return p, fmt.Errorf("a @prod check is https only")
	case p.Tag == "ci" && !check:
		return p, fmt.Errorf(`a @ci scenario needs "check: <check run name>"`)
	}
	if p.Tag != "prod" {
		p.URL = ""
	}
	return p, nil
}

func isScenarioTag(t string) bool {
	for _, s := range ScenarioTags {
		if s == t {
			return true
		}
	}
	return false
}

// ScenarioWithText is the id of the scenario that has exactly this text now, "" when
// none has. One that was edited or removed since is another scenario, or none.
func (t *Task) ScenarioWithText(text string) string {
	for i := range t.Scenarios {
		if text != "" && t.Scenarios[i].Text == text {
			return t.Scenarios[i].ID
		}
	}
	return ""
}
