// Package usagelimit recognises a turn that ended because the agent's login used
// up its plan, and says how long to wait. Such a turn is not a failure of the
// work: nothing was tried, and the same session can go on after the reset.
package usagelimit

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Stop is a turn that ended at the limit.
type Stop struct {
	// Said is what the agent's program said, at most maxSaid bytes.
	Said string
	// ResetAt is when the limit opens again; zero when it was not said.
	ResetAt time.Time
	// Unsure: the message is that of any refused request, a short throttling too. It
	// is a limit only when the login is known to be used up, see Confirm.
	Unsure bool
}

func (s *Stop) Error() string { return "usage limit: " + s.Said }

const maxSaid = 250

// stopRe is narrow and tied to the beginning on purpose: an ordinary error taken
// for a limit would wait instead of failing, and the text of a failed turn can be
// the agent's own. A spend limit is not among them: no reset opens it, only a
// person does.
var stopRe = regexp.MustCompile(`(?i)^\W*(?:` +
	`you['’]ve hit your (?:(?:session|usage|weekly|monthly|daily|5-hour|opus|sonnet|haiku|fable) )?limit\b` +
	`|(?:claude (?:ai )?)?(?:(?:session|usage|weekly|monthly|5-hour) )limit reached\b` +
	`|usage_limit_exceeded\b` +
	`)`)

// refusedRe is what is left of a limit behind a model gateway.
var refusedRe = regexp.MustCompile(`(?i)^\W*api error: (?:request rejected \(429\)|429\b|503 [^\n]{0,40}no account available)`)

// moneyRe tells a refusal for money apart: a gateway answers it with a 429 too.
// Only there: Codex names credits beside a limit that does reset.
var moneyRe = regexp.MustCompile(`(?is)^\W*api error:.*\b(?:quota|budget|credits?|billing|spend|balance|insufficient_quota)\b`)

// Detect reads the error of a failed turn; now tells the day of a bare clock
// time, in the zone of the computer the agent runs on.
func Detect(said string, now time.Time) (*Stop, bool) {
	said = strings.TrimSpace(said)
	unsure := refusedRe.MatchString(said)
	if !unsure && !stopRe.MatchString(said) || moneyRe.MatchString(said) {
		return nil, false
	}
	at := resetAt(said, now)
	if len(said) > maxSaid {
		said = strings.ToValidUTF8(said[:maxSaid], "")
	}
	return &Stop{Said: said, ResetAt: at, Unsure: unsure}, true
}

// resetRe reads "resets 1:40am (Asia/Tokyo)", "will reset at 5pm (UTC)", "resets
// Sep 14 at 10am (Asia/Tokyo)", "try again at 10:47 PM" and "try again at Dec
// 17th, 2026 1:15 AM". The minutes or am/pm are required: a bare number is not a time.
var resetRe = regexp.MustCompile(`(?i)(?:\bresets?|\btry again)(?:\s+(?:at|on))?\s+` +
	`(?:(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?,?\s+(?:at\s+)?)?` +
	`(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\b(?:\s*\(([^)]+)\))?`)

var months = map[string]time.Month{
	"jan": time.January, "feb": time.February, "mar": time.March, "apr": time.April, "may": time.May, "jun": time.June,
	"jul": time.July, "aug": time.August, "sep": time.September, "oct": time.October, "nov": time.November, "dec": time.December,
}

// resetAt is zero when the text names no time, or one that cannot be read for sure.
func resetAt(said string, now time.Time) time.Time {
	m := resetRe.FindStringSubmatch(said)
	if m == nil || m[5] == "" && m[6] == "" {
		return time.Time{}
	}
	hour, minute := number(m[4]), number(m[5])
	if m[6] != "" {
		if hour < 1 || hour > 12 {
			return time.Time{}
		}
		hour %= 12
		if strings.EqualFold(m[6], "pm") {
			hour += 12
		}
	}
	loc := now.Location()
	if m[7] != "" {
		l, err := time.LoadLocation(m[7])
		if err != nil {
			return time.Time{}
		}
		loc = l
	}
	if hour > 23 || minute > 59 {
		return time.Time{}
	}
	local := now.In(loc)
	if m[1] == "" {
		at := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
		// The program can say its last minute, and the text arrives a moment later.
		if at.Before(local.Add(-late)) {
			at = time.Date(local.Year(), local.Month(), local.Day()+1, hour, minute, 0, 0, loc)
		}
		return at.UTC()
	}
	year, day := local.Year(), number(m[2])
	if m[3] != "" {
		year = number(m[3])
	}
	at := time.Date(year, months[strings.ToLower(m[1])], day, hour, minute, 0, 0, loc)
	if at.Day() != day { // Feb 30
		return time.Time{}
	}
	if m[3] == "" && at.Before(local.Add(-24*time.Hour)) {
		at = at.AddDate(1, 0, 0)
	}
	return at.UTC()
}

// late is how far in the past a clock time still means today.
const late = 10 * time.Minute

func number(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}
