package orchestrator

import "time"

// Price is what the own work of the orchestrator costs.
type Price struct {
	// Ticks began today, TodayUSD is what its sessions cost today: also for a tick
	// that began yesterday.
	Ticks    int
	TodayUSD float64
	// Ended of those ticks are over, and EndedUSD is what they cost.
	Ended    int
	EndedUSD float64
	// Each event started a session of its own before: how many of those the sums
	// are of, what they cost, and the time they took place in. Runs is 0 when none
	// is known any more.
	Runs   int
	RunUSD float64
	Span   time.Duration
}

// PerDay is what those runs cost in 24 hours, 0 when they are of a shorter time
// than an hour.
func (p *Price) PerDay() float64 {
	if p.Span < time.Hour {
		return 0
	}
	return p.RunUSD * 24 / p.Span.Hours()
}
