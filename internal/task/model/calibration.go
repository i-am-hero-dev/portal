// Package model — calibration.go: how far the owner trusts what each agent
// claims, counted from the owner's verdicts on scenarios (HERO-143).
package model

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// MinJudged is how many judged scenarios a rate needs before it is shown:
// under it a hit rate is one or two coin flips, not a trend.
const MinJudged = 5

// UnknownAgent names verdicts given before the answering agent was kept.
const UnknownAgent = "unknown"

// CalibrationRow counts the "pass" claims of one group (an agent, an
// evidence kind or a confidence bucket) that the owner judged.
type CalibrationRow struct {
	Name     string
	Accepted int
	Rejected int
}

// Judged is how many of the group's pass claims got a verdict.
func (r CalibrationRow) Judged() int { return r.Accepted + r.Rejected }

// Rate is the share of judged claims the owner accepted, as "85%", or "—"
// while fewer than MinJudged were judged. The raw counts are shown next to it.
func (r CalibrationRow) Rate() string {
	if r.Judged() < MinJudged {
		return "—"
	}
	return fmt.Sprintf("%d%%", (r.Accepted*100+r.Judged()/2)/r.Judged())
}

// Calibration is the three tables of the calibration page.
type Calibration struct {
	ByAgent   []CalibrationRow
	ByKind    []CalibrationRow
	Buckets   []CalibrationRow // fixed order: 0-50, 50-80, 80-100
	Judged    int              // pass claims judged in total
	Untracked int              // of those, given before the confidence was kept (not in Buckets)
}

// bucketNames are the confidence buckets, low to high.
var bucketNames = [3]string{"0-50", "50-80", "80-100"}

func bucketIndex(confidence int) int {
	switch {
	case confidence >= 80:
		return 2
	case confidence >= 50:
		return 1
	}
	return 0
}

// ComputeCalibration counts the owner's verdicts on "pass" claims: only a
// claim of pass can be over-trusted, so fail / partial / not_run answers
// are left out. Verdicts without an agent (given before it was kept) count
// under UnknownAgent and are left out of the confidence buckets, where a
// missing confidence would read as 0.
func ComputeCalibration(tasks []*Task) Calibration {
	agents := map[string]*CalibrationRow{}
	kinds := map[string]*CalibrationRow{}
	var buckets [3]CalibrationRow
	for i := range buckets {
		buckets[i].Name = bucketNames[i]
	}
	var cal Calibration
	for _, t := range tasks {
		// Current verdicts plus the archived ones a re-report cleared: reading
		// only the current ones would let an agent that was rejected and then
		// fixed its answer keep a perfect hit rate (survivorship bias).
		all := append(slices.Clone(t.VerdictHistory), t.Verdicts...)
		for i := range all {
			v := &all[i]
			result, kind, _ := strings.Cut(v.Claimed, "/")
			if result != "pass" || (v.Verdict != VerdictAccepted && v.Verdict != VerdictRejected) {
				continue
			}
			name := v.Agent
			if name == "" {
				name = UnknownAgent
			}
			rows := []*CalibrationRow{row(agents, name), row(kinds, kind)}
			// Bucket only a confidence the agent really sent. Verdicts kept
			// before ConfidenceSet existed have a non-zero confidence when
			// one was sent, so that still counts.
			if v.Agent != "" && (v.ConfidenceSet || v.Confidence > 0) {
				rows = append(rows, &buckets[bucketIndex(v.Confidence)])
			} else {
				cal.Untracked++
			}
			cal.Judged++
			for _, r := range rows {
				if v.Verdict == VerdictAccepted {
					r.Accepted++
				} else {
					r.Rejected++
				}
			}
		}
	}
	cal.ByAgent, cal.ByKind, cal.Buckets = sorted(agents), sorted(kinds), buckets[:]
	return cal
}

func row(m map[string]*CalibrationRow, name string) *CalibrationRow {
	if m[name] == nil {
		m[name] = &CalibrationRow{Name: name}
	}
	return m[name]
}

// sorted lists the rows by most judged first, then by name, so the page is
// stable between loads.
func sorted(m map[string]*CalibrationRow) []CalibrationRow {
	out := make([]CalibrationRow, 0, len(m))
	for _, r := range m {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Judged() != out[j].Judged() {
			return out[i].Judged() > out[j].Judged()
		}
		return out[i].Name < out[j].Name
	})
	return out
}
