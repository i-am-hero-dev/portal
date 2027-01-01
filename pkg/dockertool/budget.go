package dockertool

import (
	"os"
	"strconv"
	"testing"
	"time"
)

// budgetTries is how often WithinBudget tries.
const budgetTries = 20

// budgetPause is how long it waits after a slow try. Other tests can take the
// machine for many seconds: twenty tries in a row would all fall into that time.
const budgetPause = 1500 * time.Millisecond

// WithinBudget runs do until one run takes less than limit, and fails the test
// when none does. The time is the machine's, not only the code's, so a single
// run says little while other tests run beside this one. It checks the fastest
// run: a slow first one is only logged. do must be fit to run again.
//
// TEST_BUDGET_FACTOR multiplies the limit on a machine known to be slower than
// a developer's: the CI runners set it.
//
// A build with the race detector is not what ships and takes several times as
// long, how many depends on the code. There do runs once, for what it checks, and
// its time is not judged: make test-budgets does that in a normal build.
func WithinBudget(t testing.TB, limit time.Duration, do func()) {
	t.Helper()
	WithinBudgetAfter(t, limit, func() {}, do)
}

// WithinBudgetAfter is WithinBudget with something to prepare before each run,
// which does not count: the runs can reach over half a minute, and what do needs
// may be too old by then.
func WithinBudgetAfter(t testing.TB, limit time.Duration, prepare, do func()) {
	t.Helper()
	if raceDetector {
		prepare()
		do()
		t.Logf("the time is not judged with the race detector: make test-budgets does")
		return
	}
	judge(t, limit, prepare, do)
}

func judge(t testing.TB, limit time.Duration, prepare, do func()) {
	t.Helper()
	if v := os.Getenv("TEST_BUDGET_FACTOR"); v != "" {
		factor, err := strconv.Atoi(v)
		if err != nil || factor < 1 {
			t.Fatalf("TEST_BUDGET_FACTOR must be a whole number from 1: %q", v)
		}
		limit *= time.Duration(factor)
	}
	best := time.Hour
	for i := range budgetTries {
		prepare()
		start := time.Now()
		do()
		took := time.Since(start)
		if took < limit {
			t.Logf("within the budget: %v of %v", took, limit)
			return
		}
		t.Logf("run %d is over the budget: %v of %v", i+1, took, limit)
		best = min(best, took)
		if i < budgetTries-1 {
			time.Sleep(budgetPause)
		}
	}
	t.Fatalf("over the budget: the best of %d runs took %v, the limit is %v", budgetTries, best, limit)
}
