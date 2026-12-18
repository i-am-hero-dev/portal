package runnercli

import (
	"fmt"
	"strings"
)

// The step text of an auto run (HERO-285 item 6): which node, which try,
// and the verify error counts so far, e.g. "verify red · try 2 · errors
// 9 → 5". It goes to the hub with the heartbeats and shows on the run line.

func stepAgent(try, maxTries int, errs []int) string {
	s := fmt.Sprintf("agent · try %d of %d", try, maxTries)
	if len(errs) > 0 {
		s += " · errors " + joinInts(errs)
	}
	return s
}

// stepVerify: pass nil while verify runs, the result once it is known.
func stepVerify(try int, errs []int, pass *bool) string {
	var b strings.Builder
	switch {
	case pass == nil:
		fmt.Fprintf(&b, "verify · try %d", max(try, 1))
	case *pass:
		b.WriteString("verify green")
	default:
		fmt.Fprintf(&b, "verify red · try %d", try)
	}
	if len(errs) > 0 {
		b.WriteString(" · errors " + joinInts(errs))
	}
	return b.String()
}
