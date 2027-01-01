package model

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// MaxDoctorLines is how many doctor lines the hub stores of one status.
const MaxDoctorLines = 40

// KeeperLine starts the name of the doctor line of one keeper: a machine may hold many.
const KeeperLine = "keeper "

// FitDoctor makes checks fit into limit lines: keeper lines give way first, those without a
// warning before the others. cut is how many lines are not in kept. The order stays.
func FitDoctor(checks []Check, limit int) (kept, cut []Check) {
	if len(checks) <= limit {
		return checks, nil
	}
	order := make([]int, len(checks))
	for i := range order {
		order[i] = i
	}
	rank := func(c Check) int {
		switch {
		case !strings.HasPrefix(c.Name, KeeperLine):
			return 0
		case c.Level != CheckOK:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(rank(checks[a]), rank(checks[b])) })
	keep := order[:max(limit, 0)]
	slices.Sort(keep)
	for i := range checks {
		if _, ok := slices.BinarySearch(keep, i); ok {
			kept = append(kept, checks[i])
		} else {
			cut = append(cut, checks[i])
		}
	}
	return kept, cut
}

// FoldDoctor is FitDoctor with one line of the limit that counts what was left out by level.
func FoldDoctor(checks []Check, limit int) []Check {
	if len(checks) <= limit {
		return checks
	}
	kept, cut := FitDoctor(checks, limit-1)
	level, counts := CheckOK, map[string]int{}
	for _, c := range cut {
		counts[c.Level]++
	}
	var parts []string
	for _, l := range []string{CheckFail, CheckWarn, CheckOK} {
		if counts[l] == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%d %s", counts[l], l))
		if level == CheckOK {
			level = l
		}
	}
	return append(kept, Check{Name: "more lines", Level: level,
		Detail: fmt.Sprintf("and %d more, mostly keepers: %s", len(cut), strings.Join(parts, ", "))})
}
