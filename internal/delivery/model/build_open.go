package model

// BuildOpen reports that the head of p has a build, the check that a label starts, that is not
// known to be green, and its name. A pull request into another branch is not built. Only a
// look says green: it alone tells the label's own run from a check of the same name.
func (p *PR) BuildOpen() (check string, open bool) {
	if p.Base != "" {
		return "", false
	}
	g, ci := p.GateNow(), p.CI
	name := p.Build // a head without a look of its own has the build that an earlier one had
	if g != nil && (g.BuildKnown || g.Build != "") {
		name = g.Build
	}
	// A run that failed after the look counts; one of a check of another name does not.
	if ci != nil && !ci.Passed && (name == "" && g == nil || ci.Check == name) && (g == nil || ci.EndedAt.After(g.At)) {
		return ci.Check, true
	}
	if g != nil && (g.Built || g.BuildKnown && g.Build == "") {
		return "", false
	}
	return name, name != ""
}

// BuildUnknown reports that nothing says whether the head has a build: no look read the
// rules for it, and no earlier head had one.
func (p *PR) BuildUnknown() bool {
	g := p.GateNow()
	return p.Base == "" && p.CI == nil && p.Build == "" && (g == nil || !g.BuildKnown && !g.Built && g.Build == "")
}
