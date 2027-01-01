package mg

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// maxTrace is how many commands of a request are kept one by one. A page runs about 25.
const maxTrace = 60

// ran is one finished command: when it began, counted from the start of the request.
type ran struct {
	command  string
	from, to time.Duration
}

// Trace has the commands of the request in the order in which they began, each as
// "find tasks 3.1+12.9": it began 3.1 ms after the request and took 12.9 ms. Commands
// that ran at the same time overlap, those that waited for each other do not. Names only,
// never a filter or a value. left is how many more there were than are kept.
func (s *OpStats) Trace() (trace []string, left int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := slices.Clone(s.trace)
	slices.SortStableFunc(list, func(a, b ran) int { return cmp.Compare(a.from, b.from) })
	for _, r := range list {
		trace = append(trace, fmt.Sprintf("%s %.1f+%.1f", r.command, ms(r.from), ms(r.to-r.from)))
	}
	return trace, int(s.ops.Load()) - len(list)
}

// Wait is the time in which at least one command ran, among those that are kept:
// parallel ones count once. What is left of the latency is not MongoDB.
func (s *OpStats) Wait() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := slices.Clone(s.trace)
	slices.SortFunc(list, func(a, b ran) int { return cmp.Compare(a.from, b.from) })
	var sum, end time.Duration
	for _, r := range list {
		if r.to > end {
			sum += r.to - max(r.from, end)
			end = r.to
		}
	}
	return sum
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
