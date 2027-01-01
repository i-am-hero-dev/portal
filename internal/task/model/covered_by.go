package model

import (
	"errors"
	"fmt"
	"strings"
)

// CoveredBy names a task that did, or will do, a part of the work, so that nothing of
// it was left to do here. It says what was so when the report was written: the named
// task may have changed since.
type CoveredBy struct {
	TaskKey string `bson:"taskKey" json:"task_key"`
	What    string `bson:"what"    json:"what"` // the part of the work
	// Evidence shows that a done task has it, such as a commit or a test.
	Evidence string `bson:"evidence,omitempty" json:"evidence,omitempty"`
}

// normalizeCoveredBy trims and checks the list in place. Whether the named tasks exist
// and need evidence is for the caller, who can look them up.
func (r *Report) normalizeCoveredBy() error {
	if len(r.CoveredBy) == 0 {
		r.CoveredBy = nil
		return nil
	}
	if r.State != ReportReadyForReview || !r.NoCode {
		return errors.New("covered_by goes only with state ready_for_review and no_code true")
	}
	if len(r.CoveredBy) > maxReportItems {
		return fmt.Errorf("at most %d covered_by", maxReportItems)
	}
	for i := range r.CoveredBy {
		c := &r.CoveredBy[i]
		c.TaskKey, c.What, c.Evidence = strings.TrimSpace(c.TaskKey), strings.TrimSpace(c.What), strings.TrimSpace(c.Evidence)
		switch {
		case c.TaskKey == "":
			return fmt.Errorf("covered_by %d: task_key is required", i+1)
		case c.What == "":
			return fmt.Errorf("covered_by %d: what is required: the part of the work that %s covers", i+1, c.TaskKey)
		case len([]rune(c.What)) > maxReportItemLen || len([]rune(c.Evidence)) > maxReportItemLen:
			return fmt.Errorf("covered_by %d: what and evidence are at most %d characters each", i+1, maxReportItemLen)
		}
	}
	return nil
}

// String is the entry in a line: "DEMO-2: the import; evidence: commit a1b2c3d".
func (c *CoveredBy) String() string {
	s := c.TaskKey + ": " + c.What
	if c.Evidence != "" {
		s += "; evidence: " + c.Evidence
	}
	return s
}

func (r *Report) coveredLines() []string {
	lines := make([]string, len(r.CoveredBy))
	for i := range r.CoveredBy {
		lines[i] = r.CoveredBy[i].String()
	}
	return lines
}
