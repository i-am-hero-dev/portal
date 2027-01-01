package views

import (
	"fmt"
	"time"

	"iamhero.dev/internal/admin/model"
)

// sysStat is a cell of the System panel: a stat plus a tone. A value that
// needs the owner's attention is drawn as a chip (the word stays, so colour is
// never the only signal); a healthy one stays plain text.
type sysStat struct {
	stat
	// Tone is "" (plain), "red" or toneAmber.
	Tone string
}

// chipClass is the chip class of the tone, "" when the value is plain.
func (s sysStat) chipClass() string {
	switch s.Tone {
	case "red":
		return "t-chip t-s-red"
	case toneAmber:
		return "t-chip t-s-amber"
	}
	return ""
}

const toneAmber = "amber"

// systemStats are the cells of the System panel: the waiter, the runners and
// the failures of the last 24 hours.
func systemStats(s *model.System) []sysStat {
	runners := sysStat{stat: stat{"runners online", fmt.Sprintf("%d / %d", s.Runners.Online, s.Runners.Paired), "of " + fmt.Sprint(s.Runners.Paired) + " paired"}}
	if s.Runners.Paired == 0 {
		runners.Note = "none paired"
	}
	waiter := waiterStat(s.Waiter, s.Now)
	workers := sysStat{stat: stat{"waiter workers", pollersText(s.Waiter, s.Now), "polling the queue"}}
	failures := workflowsStat(s.Errors)
	mailFailures := countStat("failed sign-in emails 24h", 0, false, "")
	if s.Errors.FailedMagicLinkMail != nil {
		mailFailures = countStat(mailFailures.Label, *s.Errors.FailedMagicLinkMail, true, "delivery failed or timed out")
	}
	if s.TemporalStale {
		note := "last sampled " + agoText(s.Now.Sub(s.TemporalSampleAt))
		waiter = sysStat{stat: stat{waiter.Label, "stale", note}, Tone: toneAmber}
		workers = sysStat{stat: stat{workers.Label, "stale", note}, Tone: toneAmber}
		failures = sysStat{stat: stat{failures.Label, "stale", note}, Tone: toneAmber}
		mailFailures = sysStat{stat: stat{mailFailures.Label, "stale", note}, Tone: toneAmber}
	}
	return []sysStat{
		waiter,
		workers,
		runners,
		countStat("failed runs 24h", s.Errors.FailedRuns, true, "agent runs"),
		failures,
		mailFailures,
	}
}

// pollersText is the number of workers polling the queue now: "unknown" when
// Temporal could not be asked, and 0 when the waiter is not up, because
// Temporal keeps listing a worker for a while after it stopped and the tile
// must not contradict the waiter tile.
func pollersText(w model.Waiter, now time.Time) string {
	switch {
	case !w.Known:
		return "unknown"
	case !w.Up(now):
		return "0"
	}
	return fmt.Sprint(w.Pollers)
}

// countStat is a failure count: red when above zero.
func countStat(label string, n int64, known bool, note string) sysStat {
	st := sysStat{stat: stat{label, fmt.Sprint(n), note}}
	if !known {
		return sysStat{stat: stat{label, "unknown", "Temporal did not answer"}, Tone: toneAmber}
	}
	if n > 0 {
		st.Tone = "red"
	}
	return st
}

// waiterStat says whether the waiter polls its queue. "unknown" (Temporal
// could not be asked) is kept apart from "down" (Temporal answered: nobody
// polls), because they need different fixes.
func waiterStat(w model.Waiter, now time.Time) sysStat {
	switch {
	case !w.Known:
		return sysStat{stat: stat{"waiter", "unknown", "Temporal did not answer"}, Tone: toneAmber}
	case w.Up(now):
		return sysStat{stat: stat{"waiter", "up", "polled " + agoText(now.Sub(*w.LastPollAt))}}
	case w.LastPollAt != nil:
		return sysStat{stat: stat{"waiter", "down", "last poll " + agoText(now.Sub(*w.LastPollAt))}, Tone: "red"}
	default:
		return sysStat{stat: stat{"waiter", "down", "nothing polls the queue"}, Tone: "red"}
	}
}

// workflowsStat is the failed-workflow count, "unknown" when Temporal could
// not be asked.
func workflowsStat(e model.Errors) sysStat {
	st := countStat("failed workflows 24h", e.FailedWorkflows, e.WorkflowsKnown, "failed or timed out")
	return st
}

// asOfText is the time the numbers were read, "12:30:05 UTC".
func asOfText(t time.Time) string { return t.UTC().Format("15:04:05") + " UTC" }

// agoText is a short age, "12s ago" / "3 min ago" / "2 h ago".
func agoText(d time.Duration) string {
	switch {
	case d < 0:
		d = 0
		fallthrough
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
}
