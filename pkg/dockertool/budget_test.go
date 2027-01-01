package dockertool

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// failed notes a Fatalf instead of ending the test.
type failed struct {
	testing.TB
	yes bool
}

func (f *failed) Helper()               {}
func (f *failed) Logf(string, ...any)   {}
func (f *failed) Fatalf(string, ...any) { f.yes = true }

func TestWithinBudget(t *testing.T) {
	ends := func(limit time.Duration, do func()) bool {
		f := &failed{}
		synctest.Test(t, func(*testing.T) { judge(f, limit, func() {}, do) })
		return f.yes
	}
	slow := func() { time.Sleep(2 * time.Millisecond) }
	t.Setenv("TEST_BUDGET_FACTOR", "")
	require.True(t, ends(time.Millisecond, slow), "slow code fails")
	require.False(t, ends(3*time.Millisecond, slow))

	busy := time.Time{}
	require.False(t, ends(80*time.Millisecond, func() {
		if busy.IsZero() {
			busy = time.Now().Add(20 * time.Second)
		}
		if time.Now().Before(busy) {
			time.Sleep(90 * time.Millisecond)
		}
	}), "other tests that take the machine for a while are forgiven")

	prepared, runs := 0, 0
	f := &failed{}
	synctest.Test(t, func(*testing.T) {
		judge(f, 80*time.Millisecond, func() {
			prepared++
			time.Sleep(time.Second)
		}, func() {
			runs++
			require.Equal(t, runs, prepared, "prepared before each run")
			if runs < 3 {
				time.Sleep(90 * time.Millisecond)
			}
		})
	})
	require.False(t, f.yes, "what it prepares does not count")
	require.Equal(t, 3, runs)

	t.Setenv("TEST_BUDGET_FACTOR", "50")
	require.False(t, ends(time.Millisecond, slow), "a slow machine gets more time")
}

// With the race detector the code runs once, for what it checks, and no time fails
// it. In a normal build a slow one fails.
func TestWithinBudget_IsJudgedInANormalBuild(t *testing.T) {
	t.Setenv("TEST_BUDGET_FACTOR", "")
	prepared, runs, want := 0, 0, budgetTries
	if raceDetector {
		want = 1
	}
	f := &failed{}
	synctest.Test(t, func(*testing.T) {
		WithinBudgetAfter(f, time.Millisecond, func() { prepared++ }, func() {
			runs++
			time.Sleep(2 * time.Millisecond)
		})
	})
	require.Equal(t, !raceDetector, f.yes)
	require.Equal(t, want, runs)
	require.Equal(t, want, prepared)
}
