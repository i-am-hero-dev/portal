package model

import (
	"errors"
	"fmt"
	"strings"
)

// PreRead is one read of the work by another model before it was handed over.
type PreRead struct {
	Model    string          `bson:"model"             json:"model"`
	CostUSD  *float64        `bson:"costUSD,omitempty" json:"cost_usd,omitempty"` // nil: not known
	Findings PreReadFindings `bson:"findings"          json:"findings"`
	Fixed    int             `bson:"fixed"             json:"fixed"` // of the findings, before the hand-over
	Classes  []string        `bson:"classes,omitempty" json:"classes,omitempty"`
}

// PreReadFindings counts what a read found by severity.
type PreReadFindings struct {
	Blocker int `bson:"blocker" json:"blocker"`
	Should  int `bson:"should"  json:"should"`
	Nit     int `bson:"nit"     json:"nit"`
}

func (f PreReadFindings) total() int { return f.Blocker + f.Should + f.Nit }

const (
	maxPreReads       = 10
	maxPreReadModel   = 60
	maxPreReadClasses = 10
	maxPreReadClass   = 60
	maxPreReadCount   = 1000 // of one severity; fixed goes up to the sum of the three
	maxPreReadCost    = 1000
)

// normalizePreReads trims and checks them in place. nil (not told) and an empty
// list (there was none) stay what they are.
func normalizePreReads(reads []PreRead) error {
	if len(reads) > maxPreReads {
		return fmt.Errorf("at most %d pre_reads", maxPreReads)
	}
	for i := range reads {
		if err := reads[i].normalize(); err != nil {
			return fmt.Errorf("pre_reads %d: %w", i+1, err)
		}
	}
	return nil
}

func (p *PreRead) normalize() error {
	p.Model = strings.Join(strings.Fields(p.Model), " ")
	if p.Model == "" || len([]rune(p.Model)) > maxPreReadModel {
		return fmt.Errorf("model is required, max %d characters", maxPreReadModel)
	}
	// Written so that NaN is refused too.
	if p.CostUSD != nil && !(*p.CostUSD >= 0 && *p.CostUSD <= maxPreReadCost) {
		return fmt.Errorf("cost_usd must be 0 to %d; leave it out when it is not known", maxPreReadCost)
	}
	if p.CostUSD != nil && *p.CostUSD == 0 {
		p.CostUSD = new(float64) // not -0
	}
	f := p.Findings
	for _, n := range []int{f.Blocker, f.Should, f.Nit} {
		if n < 0 || n > maxPreReadCount {
			return fmt.Errorf("each count of findings must be 0 to %d", maxPreReadCount)
		}
	}
	if p.Fixed < 0 || p.Fixed > f.total() {
		return errors.New("fixed must be 0 to the number of findings")
	}
	if len(p.Classes) > maxPreReadClasses {
		return fmt.Errorf("at most %d classes", maxPreReadClasses)
	}
	var classes []string
	for _, c := range p.Classes {
		c = strings.Join(strings.Fields(c), " ")
		if len([]rune(c)) > maxPreReadClass {
			return fmt.Errorf("a class is longer than %d characters", maxPreReadClass)
		}
		if c != "" {
			classes = append(classes, c)
		}
	}
	if len(classes) > 0 && f.total() == 0 {
		return errors.New("classes are the kinds of the findings, and there are none")
	}
	p.Classes = classes
	return nil
}

// String is the read in a few words: "Fable, $1.20: 1 blocker, 2 should; fixed 3 of 3 (races)".
func (p *PreRead) String() string {
	cost := "cost not known"
	if p.CostUSD != nil {
		cost = fmt.Sprintf("$%.2f", *p.CostUSD)
		if *p.CostUSD > 0 && *p.CostUSD < 0.01 {
			cost = "under $0.01"
		}
	}
	var found []string
	for _, c := range []struct {
		n    int
		name string
	}{{p.Findings.Blocker, "blocker"}, {p.Findings.Should, "should"}, {p.Findings.Nit, "nit"}} {
		if c.n > 0 {
			found = append(found, fmt.Sprintf("%d %s", c.n, c.name))
		}
	}
	text := "nothing found"
	if len(found) > 0 {
		text = fmt.Sprintf("%s; fixed %d of %d", strings.Join(found, ", "), p.Fixed, p.Findings.total())
	}
	if len(p.Classes) > 0 {
		text += " (" + strings.Join(p.Classes, ", ") + ")"
	}
	return p.Model + ", " + cost + ": " + text
}

// PreReadLines has one line per read: "none" for an empty list, nothing when the
// report does not tell.
func (r *Report) PreReadLines() []string {
	if r.PreReads == nil {
		return nil
	}
	if len(r.PreReads) == 0 {
		return []string{"none"}
	}
	lines := make([]string, len(r.PreReads))
	for i := range r.PreReads {
		lines[i] = r.PreReads[i].String()
	}
	return lines
}
