package views

import (
	"fmt"
	"strings"

	"iamhero.dev/internal/admin/model"
)

// sparkSteps are the block characters of the day-by-day line, lowest first.
const sparkSteps = "▁▂▃▄▅▆▇█"

// sparkline draws one character per day: a dot for a day with no sign-ups,
// else a block whose height is the day's share of the busiest day. Text, not
// an image or inline style, so it stays under the page's script and style
// rules and a screen reader gets the numbers from the table beside it.
func sparkline(days []model.DayCount) string {
	var top int64
	for _, d := range days {
		top = max(top, d.N)
	}
	steps := []rune(sparkSteps)
	out := make([]rune, 0, len(days))
	for _, d := range days {
		if d.N == 0 {
			out = append(out, '·')
			continue
		}
		// ceil keeps a day with one sign-up visible next to a busy one
		i := int((d.N*int64(len(steps)) + top - 1) / top)
		out = append(out, steps[i-1])
	}
	return string(out)
}

// barText is a row bar in blocks, scaled so the biggest group is 20 wide
// and any non-empty group gets at least one block.
func barText(n, top int64) string {
	if n <= 0 || top <= 0 {
		return ""
	}
	return strings.Repeat("█", int(max(1, n*20/top)))
}

// groupTop is the biggest count of a list, the scale of its bars.
func groupTop(list []model.Count) int64 {
	var top int64
	for _, c := range list {
		top = max(top, c.N)
	}
	return top
}

// busiestDay is the day with the most sign-ups ("none" when nobody signed up).
func busiestDay(days []model.DayCount) (value, note string) {
	var best model.DayCount
	for _, d := range days {
		if d.N > best.N {
			best = d
		}
	}
	if best.N == 0 {
		return "none", "in 30 days"
	}
	return fmt.Sprint(best.N), dayText(best.Day)
}

// signupStats are the five cells above the line, filling the tile row like
// the Summary: the total, the busiest day, the top source, the top country and
// how many accounts have no record.
func signupStats(s *model.SignupStats) []stat {
	v, note := busiestDay(s.Days)
	return []stat{
		{"sign-ups 30d", fmt.Sprint(s.Total), "since " + dayText(s.Since)},
		{"busiest day", v, note},
		topStat("top source", s.BySource),
		topStat("top country", s.ByCountry),
		{"no record", fmt.Sprint(s.NoRecord), "made before the record"},
	}
}

// topStat is the biggest group of a list as a cell: its name and its count.
// The lists are sorted biggest first, so it is the first entry.
func topStat(label string, list []model.Count) stat {
	if len(list) == 0 {
		return stat{label, "none", ""}
	}
	name := []rune(list[0].Label)
	if len(name) > 22 { // a long host must not push the tile wider than its column
		name = append(name[:21], '…')
	}
	return stat{label, string(name), fmt.Sprintf("%d sign-ups", list[0].N)}
}

// sparkCaption says what the line spans and its peak, since the line has no axis.
func sparkCaption(s *model.SignupStats) string {
	var peak int64
	for _, d := range s.Days {
		peak = max(peak, d.N)
	}
	return fmt.Sprintf("%s → %s · peak %d a day", dayText(s.Since), dayText(s.Days[len(s.Days)-1].Day), peak)
}

// intText prints a count.
func intText(n int64) string { return fmt.Sprint(n) }
