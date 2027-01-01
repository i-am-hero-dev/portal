package model

// ReviewPoint is one finding: how bad, where, what, and the fix if known.
type ReviewPoint struct {
	CoveredBy   string `bson:"coveredBy,omitempty" json:"covered_by,omitempty"`
	Reused      bool   `bson:"-" json:"-"`
	Destination string `bson:"destination,omitempty" json:"destination,omitempty"`
	AgainAfter  string `bson:"againAfter,omitempty" json:"again_after,omitempty"`
	Severity    string `bson:"severity"      json:"severity"`
	Where       string `bson:"where"         json:"where"`
	What        string `bson:"what"          json:"what"`
	Fix         string `bson:"fix,omitempty" json:"fix,omitempty"`
	// Reached is how a should is reached and what the user sees then.
	Reached string `bson:"reached,omitempty" json:"reached,omitempty"`
	// Unfixed: an earlier back named this point already and it was still open.
	Unfixed bool `bson:"unfixed,omitempty" json:"unfixed,omitempty"`
	// Scenario is the test the reviewer asks for. It is added to the task that fixes
	// the finding, and stays here too: adding it may fail.
	Scenario string `bson:"scenario,omitempty" json:"scenario,omitempty"`
	// ScenarioID: the reviewed task had the scenario already, under this id. Others may
	// edit or remove it, so Scenario has the text it had then, and only that counts later.
	ScenarioID string `bson:"scenarioID,omitempty" json:"scenarioID,omitempty"`
	// NoTest says why no test can show it.
	NoTest string `bson:"noTest,omitempty" json:"noTest,omitempty"`
	// NewCase: a new case of an earlier finding. Normalize makes it a follow-up unless it is hard; it is not stored.
	NewCase bool `bson:"-" json:"-"`
	// Path is the file that Where starts with, "" when it starts with none. Normalize sets
	// it. It is good only for a comparison with real file names: nothing checked it.
	Path string `bson:"path,omitempty" json:"-"`
	// Likelihood is how likely it is to hit production (review_likelihood.go); every
	// point of review_task has one. Points from before, and from an older runner, have none.
	Likelihood string `bson:"likelihood,omitempty" json:"likelihood,omitempty"`
	// Harm names lost data, a security hole, a broken main or a merge or deploy without
	// an ok, which send the task back at any likelihood.
	Harm string `bson:"harm,omitempty" json:"harm,omitempty"`
}
