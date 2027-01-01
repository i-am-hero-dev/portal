package views

import (
	"net/url"
	"time"

	"github.com/a-h/templ"
	"iamhero.dev/internal/task/model"
)

// This file holds the view models of the Scenarios page, /t/KEY/scenarios
// (HERO-239). The page shows one card per scenario in the centre and the
// raw evidence of the selected one (the check exchange, history, spec) in a
// right sheet, as docs/design-language.md §9 describes. The builders are in
// scenario_page_build.go; none of these types is persisted.

// Stamp is a time as the page shows it. Short is for lanes and history
// rows (clock time today, else month-day and clock time), Clock and Full
// for the tooltip and the key-value rows, ISO for the datetime attribute.
type Stamp struct{ Short, Clock, Full, ISO string }

// newStamp formats t in UTC, relative to now only in how short it is.
func newStamp(t, now time.Time) Stamp {
	if t.IsZero() {
		return Stamp{Short: "—"}
	}
	u := t.UTC()
	s := Stamp{Clock: u.Format("15:04:05"), Full: u.Format("2006-01-02 15:04:05") + " UTC", ISO: u.Format(time.RFC3339)}
	if u.Format(time.DateOnly) == now.UTC().Format(time.DateOnly) {
		s.Short = u.Format("15:04")
	} else {
		s.Short = u.Format("01-02 15:04")
	}
	return s
}

// ScenarioPageData is everything the page needs. Counts come from the
// cards, so a rail and the summary strip can never disagree.
type ScenarioPageData struct {
	TaskID, Key, ProjectID, ProjectKey string
	// Selected is the scenario open in the sheet (the first when the
	// request named none or an unknown one).
	Selected string
	Count    int
	// Score is 0-100 from model.ScoreAnswers; HasScore is false while there
	// is nothing to score (no answer, check or verdict yet).
	Score                               int
	HasScore                            bool
	Ticks                               int // score as 0-10 filled .t-seg ticks
	Shown, Claimed, Failed, NotReported int
	// Waiting counts scenarios the working session added itself that the
	// owner has not accepted yet: out of the score until then.
	Waiting int
	HasProd bool
	Run     *ProdRunSummary
	// RunResult is announced to screen readers after "Run @prod checks".
	RunResult       string
	Judge, InReview bool
	// Revs names what the page shows of the scenarios; a verdict sends it back.
	Revs model.ScenarioRevs
	// Status is the task's status in words ("in progress"). The page names it
	// when ACCEPT / REJECT are hidden, so the owner knows why and what opens them.
	Status string
	Cards  []ScenarioCard
	Sheet  *ScenarioSheet
}

// ProdRunSummary is the run strip's "last run" line.
type ProdRunSummary struct {
	At          Stamp
	Count, Pass int
	Fail        int
}

// ScenarioCard is one scenario in the centre list.
type ScenarioCard struct {
	ID, Tag, Name string
	// State is the rail: shown, failed, claimed or none.
	State, StateLabel string
	Selected          bool
	// DuringWork: the session holding the claim added it while it worked;
	// it waits for the owner's ACCEPT before it counts.
	DuringWork bool
	// Decided: it is an answer of the owner, so it has no edit form.
	Decided  bool
	Question string // whose answer it is, when Decided
	Author   string
	Updated  Stamp
	Lines    []gherkinLine
	Machine  *MachineLane
	Agent    *AgentLane
	Owner    *OwnerLane
}

// MachineLane is the check iamhero ran itself; Checked is false for a @prod
// scenario that has not been checked yet.
type MachineLane struct {
	Checked, Pass bool
	StatusLabel   string
	Reason        string
	At            Stamp
	// CI marks a @ci scenario (HERO-144): StatusLabel is "ci: <check name>"
	// and URL the run on github.com ("" when there is none to link).
	CI  bool
	URL string
}

// AgentLane is the agent's answer in the latest report. The report carries
// no time per answer, so the lane shows none.
type AgentLane struct {
	Answer ScenarioAnswerView
	// Quote is the evidence on one line, cut for the card.
	Quote string
	// Cut: Quote is shorter than the evidence (cut, or folded from several
	// lines), so the card offers the full text under it.
	Cut   bool
	Ticks int // confidence as 0-10 ticks
}

// OwnerLane is the owner's verdict.
type OwnerLane struct {
	Verdict, By, Note string
	At                Stamp
}

// ScenarioSheet is the right sheet of the selected scenario.
type ScenarioSheet struct {
	TaskID, ID, Name, Tag, Text string
	Prod                        bool
	// Tab is the pane shown first: check, history or spec.
	Tab string
	// Check is the machine check of a @prod scenario, nil until it ran.
	Check *CheckView
	// CI is the stored GitHub check run of a @ci scenario, nil until one was seen.
	CI *CIView
	// Answer is the agent's answer, shown on the CHECK tab of the other tags.
	Answer  ScenarioAnswerView
	History []HistoryRow
	Lines   []gherkinLine
	Author  string
	Updated Stamp
	// DuringWork as on ScenarioCard: the spec note says it waits for the owner.
	DuringWork bool
	// Question is the one whose answer a decided scenario is: it has no edit form.
	Question string
	EditOpen bool // the spec's edit form starts open (EDIT on a card)
}

// CIView is the GitHub check run of a @ci scenario for the sheet. Name and
// conclusion come from the webhook (untrusted: templ escapes them); URL is
// "" unless it is on https://github.com/ (CIRunURL).
type CIView struct {
	Pass       bool
	Name       string
	Conclusion string
	SHA        string // short sha, at most 7 characters
	URL        string
	Ran        Stamp
}

// CheckView is the stored machine check laid out as an HTTP exchange. Size,
// time and content type of the response are not stored, so none is shown.
type CheckView struct {
	Pass        bool
	StatusLabel string
	StatusClass string
	URL         string
	Ran         Stamp
	Expect      string
	Reason      string
	Body        BodyView
	// Meta is "size · time · content-type" of the response; empty for
	// checks stored before these were kept.
	Meta string
	// Runs is the last-24-runs strip, oldest first (CheckRuns).
	Runs []RunCell
}

// BodyView is the stored body excerpt: key/value lines when it is a flat
// JSON object, else the plain text.
type BodyView struct {
	Chars     int
	Truncated bool // the excerpt hit the storage cap, the body is longer
	Pairs     []BodyPair
	Text      string
}

// BodyPair is one key and value of a flat JSON body.
type BodyPair struct{ Key, Value string }

// HistoryRow is one line of the sheet's history stream.
type HistoryRow struct {
	At Stamp
	// Kind is added, edited, removed, accepted, rejected or machine.
	Kind, By, Note string
	ByID           string // the person behind By; "" = By is shown as stored
	Before, After  string
	// Agent: written by an agent (any author but the owner, "you").
	Agent bool
	Pass  bool
}

// scenarioPageURL links to the page with a scenario selected (and a tab);
// the id and key come from storage and are escaped anyway.
func scenarioPageURL(key, id, tab string) templ.SafeURL {
	u := "/t/" + url.PathEscape(key) + "/scenarios"
	if id != "" {
		u += "?s=" + url.QueryEscape(id)
		if tab != "" {
			u += "&tab=" + url.QueryEscape(tab)
		}
	}
	return templ.SafeURL(u)
}

// pageQuery marks an action of the page, so the handler answers with the
// page fragment (not the task page panel) and keeps the selection.
func pageQuery(selected string) string { return "?page=1&s=" + url.QueryEscape(selected) }

// selectAttrs make a link swap only the page body (#scen-split) and keep the
// scroll position; hx-boost still pushes the URL, so back works and a
// Cmd/Ctrl click opens a new tab.
func selectAttrs() templ.Attributes {
	return templ.Attributes{"hx-boost": "true", "hx-target": "#scen-split", "hx-select": "#scen-split", "hx-swap": "outerHTML show:none"}
}

// stateChip is the chip class of a card's state label.
func stateChip(state string) string {
	switch state {
	case "shown":
		return "t-s-green"
	case stateFailed:
		return "t-s-red"
	case "claimed":
		return "t-s-amber"
	}
	return "t-s-out"
}

// ownerLabel is the owner's verdict as the lane writes it.
func ownerLabel(verdict string) string {
	if verdict == "accepted" {
		return "✓ accepted"
	}
	return "✗ rejected"
}
