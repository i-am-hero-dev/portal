// Command teststeps tells where the time of a `go test` went: compiling, linking or
// running, and which steps took longest. The output of go test has only the run time of
// each package, in the order of their names.
//
//	go test -debug-actiongraph=steps.json ./...; go run ./scripts/teststeps steps.json
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"text/tabwriter"
	"time"
)

// step is one action of the go command; one that was not needed has no times.
type step struct {
	Mode, Package                  string
	TimeReady, TimeStart, TimeDone time.Time
}

func (s step) took() time.Duration { return s.TimeDone.Sub(s.TimeStart) }

// kind adds up the steps of one mode.
type kind struct {
	name       string
	steps      int
	took, last time.Duration
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: teststeps <file of -debug-actiongraph>")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	if err == nil {
		err = report(os.Stdout, data, 15)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "teststeps:", err)
		os.Exit(1)
	}
}

// report writes the sum of each kind of step and the longest steps. The times count from
// the first step; waited is how long a step that could begin had no free place.
func report(w io.Writer, data []byte, longest int) error {
	var all []step
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	all = slices.DeleteFunc(all, func(s step) bool { return s.TimeStart.IsZero() || s.TimeDone.IsZero() })
	if len(all) == 0 {
		_, err := fmt.Fprintln(w, "no steps")
		return err
	}
	begin := all[0].TimeStart
	for _, s := range all {
		if s.TimeStart.Before(begin) {
			begin = s.TimeStart
		}
	}
	slices.SortStableFunc(all, func(a, b step) int { return int(b.took() - a.took()) })

	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(t, "kind\tsteps\tsum\tlast ended at")
	for _, k := range kinds(all, begin) {
		fmt.Fprintf(t, "%s\t%d\t%s\t%s\n", k.name, k.steps, sec(k.took), sec(k.last))
	}
	fmt.Fprintln(t, "\nlongest\ttook\twaited\tbegan at\tended at")
	for _, s := range all[:min(longest, len(all))] {
		fmt.Fprintf(t, "%s %s\t%s\t%s\t%s\t%s\n", s.Mode, s.Package, sec(s.took()), sec(s.TimeStart.Sub(s.TimeReady)),
			sec(s.TimeStart.Sub(begin)), sec(s.TimeDone.Sub(begin)))
	}
	return t.Flush()
}

// kinds has the kind that took longest first.
func kinds(all []step, begin time.Time) []*kind {
	var out []*kind
	byName := map[string]*kind{}
	for _, s := range all {
		k := byName[s.Mode]
		if k == nil {
			k = &kind{name: s.Mode}
			byName[s.Mode], out = k, append(out, k)
		}
		k.steps++
		k.took += s.took()
		k.last = max(k.last, s.TimeDone.Sub(begin))
	}
	slices.SortStableFunc(out, func(a, b *kind) int { return int(b.took - a.took) })
	return out
}

func sec(d time.Duration) string { return fmt.Sprintf("%.1fs", d.Seconds()) }
