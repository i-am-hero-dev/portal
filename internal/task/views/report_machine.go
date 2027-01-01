package views

import (
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/task/model"
)

// WithTask is WithScenarios plus the machine checks of @prod scenarios
// (HERO-145): each scenario shows the check iamhero ran, and the score uses
// the machine result instead of the agent's answer for that scenario. The
// agent's own answer stays visible beside it.
func (d ReportsData) WithTask(t *model.Task) ReportsData {
	d = d.WithScenarios(t.Scenarios, t.Verdicts...)
	if d.Latest == nil || (len(t.ProdChecks) == 0 && len(t.CIChecks) == 0) {
		return d
	}
	for i := range d.Latest.Scenarios {
		d.Latest.Scenarios[i].Machine = t.ProdCheckOf(d.Latest.Scenarios[i].ID)
		d.Latest.Scenarios[i].CI = t.CICheckOf(d.Latest.Scenarios[i].ID)
	}
	d.Latest.Score = model.ScoreAnswers(t.Scenarios, t.MachineAnswers(d.Latest.Answers), t.Verdicts...)
	for i := range d.Latest.Scenarios {
		d.Latest.Scenarios[i].Mismatch = d.Latest.Score != nil && slices.Contains(d.Latest.Score.Mismatch, d.Latest.Scenarios[i].ID)
	}
	return d
}

// MachineLabel is the machine check in words: "machine: pass · 200".
func MachineLabel(c *model.ProdCheck) string {
	r := "fail"
	if c.Pass {
		r = "pass"
	}
	if c.Status == 0 {
		return "machine: " + r + " · no response"
	}
	return fmt.Sprintf("machine: %s · %d", r, c.Status)
}

// MachineChip is the chip class of a machine check.
func MachineChip(c *model.ProdCheck) string {
	if c.Pass {
		return "t-chip t-s-green"
	}
	return "t-chip t-s-red"
}

// CILabel is the CI check in words: "ci: pass · <check name>". The name is
// GitHub's, from the webhook: templ escapes it.
func CILabel(c *model.CICheck) string {
	r := "fail"
	if c.Pass {
		r = "pass"
	}
	return "ci: " + r + " · " + c.Name
}

// CIChip is the chip class of a CI check.
func CIChip(c *model.CICheck) string {
	if c.Pass {
		return "t-chip t-s-green"
	}
	return "t-chip t-s-red"
}

// CIRunURL is the link to the run on GitHub, "" unless it is on github.com
// (checked again here although the webhook path checked it on write).
func CIRunURL(c *model.CICheck) string {
	if strings.HasPrefix(c.URL, "https://github.com/") {
		return c.URL
	}
	return ""
}

// MachineWhen is when the check ran, UTC.
func MachineWhen(c *model.ProdCheck) string { return c.At.UTC().Format("2006-01-02 15:04") }
