package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	orchtemporal "iamhero.dev/internal/orchestrator/temporal"
	"iamhero.dev/pkg/temporaltest"
)

// Whatever step of the warning fails, and although live runs reach the limit before
// it works again: the owner gets one warning, as it was, and one stop.
func TestBudget_OneOfEachNotice(t *testing.T) {
	for _, reviews := range []bool{false, true} {
		for _, fails := range []string{"", failRead, failInsert, failAnswer, failMark} {
			t.Run(map[bool]string{false: "work", true: "reviews"}[reviews]+", "+fails, func(t *testing.T) {
				o := newOffice(t, 12*time.Hour)
				near, stop, amount := workNear, workStopped, "24.50 of 30.00"
				spend := func(total float64) { o.spends(total, 0) }
				first, later := 24.5, 30.5
				if reviews {
					near, stop, amount = reviewsNear, reviewsStopped, "18.50 of 20.00"
					spend = func(total float64) { o.spends(0, total) }
					first, later = 18.5, 24.5
				}
				spend(first)
				o.fails = fails
				o.looks(func(look int) {
					if look < 4 {
						o.env.SignalWorkflow(orchtemporal.Signal, nil) // something else happens
					}
					switch look {
					case 2:
						spend(later)
					case 5:
						o.fails = ""
					}
				})
				notes := o.wantNotes(near, stop)
				assert.Contains(t, notes[near], amount+" USD spent")
				assert.Contains(t, notes[near], "used up at about 12:")
				assert.Equal(t, fails == failRead || fails == failInsert, strings.Contains(notes[near], "This warning is from 12:00 UTC"), notes[near])
			})
		}
	}
}

// The price of the last review comes five seconds before midnight and the workflow
// gathers events for ten: it looks at the day that is over too, once.
func TestBudget_APriceJustBeforeMidnight(t *testing.T) {
	for _, fails := range []string{"", failRead, failInsert, failAnswer, failMark} {
		t.Run(fails, func(t *testing.T) {
			o := newOffice(t, 24*time.Hour-5*time.Second)
			o.spends(0, 20.1)
			o.fails = fails
			o.looks(func(look int) {
				assert.NotEqual(t, noon().Day(), o.env.Now().Day(), "the first look is on the next day")
				if look == 3 {
					o.fails = ""
				}
			})
			day := noon().Format("2 January (UTC)")
			notes := o.wantNotes("the day budget of the reviews was used up on " + day)
			for _, n := range notes {
				assert.Contains(t, n, "20.10 of 20.00 USD spent. On "+day)
			}
			if fails != failMark {
				assert.Contains(t, o.wrote.closed, model.NoticeDay(noon()))
				o.set.ClosedDay = model.NoticeDay(noon()) // as stored
			}
			o.fails = ""
			o.inbox = nil // the owner removed it
			next, err := o.svc.Wake(o.ctx, o.project, nil)
			require.NoError(t, err)
			assert.True(t, next.Over)
			assert.Empty(t, o.notes(), "one the owner removed does not come back")
		})
	}
}

// A project from before iamhero kept when a limit was set: its last day may have had
// another one, so nothing is told of it. The days after it are.
func TestBudget_TheFirstNightOfAnOldProject(t *testing.T) {
	o := newOffice(t, 24*time.Hour-5*time.Second)
	o.set.LimitSince = nil
	o.spends(0, 20.1)
	o.looks(func(int) {})
	assert.Empty(t, o.notes())
	require.Contains(t, o.wrote.closed, model.NoticeDay(noon()))
	o.set.ClosedDay = model.NoticeDay(noon()) // as stored
	o.spends(0, 20.1)
	o.env = temporaltest.NewEnv()
	o.env.SetStartTime(noon().Add(36 * time.Hour))
	o.looks(func(int) {})
	assert.Len(t, o.notes(), 1)
}

// A warning that is written hours later says from when it is.
func TestBudget_AnOldForecastSaysSo(t *testing.T) {
	o := newOffice(t, 12*time.Hour)
	o.spends(24.5, 0)
	o.fails = failInsert
	o.looks(func(look int) {
		if look == 20 {
			o.fails = ""
		}
	})
	assert.Contains(t, o.wantNotes(workNear)[workNear], "This warning is from 12:00 UTC and was not confirmed then.\n")
}

// A look in the first moment of a day comes again when the prices of the day before
// are all there.
func TestBudget_ALookAtMidnightWaits(t *testing.T) {
	o := newOffice(t, 24*time.Hour-10*time.Second)
	o.looks(func(look int) {
		if look == 2 {
			o.spendsOn(noon(), 0, 20.1) // a price of the day that is over
		}
	})
	assert.Len(t, o.notes(), 1)
}

// A warning that could not be written goes on after its day, but not after its limit.
func TestBudget_AFailedWarningEndsWithItsLimit(t *testing.T) {
	for name, c := range map[string]struct {
		limit float64
		want  int
	}{"the limit stays": {30, 1}, "another limit": {60, 0}} {
		t.Run(name, func(t *testing.T) {
			o := newOffice(t, 24*time.Hour-30*time.Second)
			o.spends(24.5, 0)
			o.fails = failInsert
			o.looks(func(look int) {
				if look == 4 {
					assert.NotEqual(t, noon().Day(), o.env.Now().Day())
					o.fails = ""
					if c.limit != o.set.DailyUSD { // as stored after the owner saved another limit
						o.set.DailyUSD = c.limit
						o.set.LimitSince = map[model.Notice]time.Time{model.NoticeNear: o.now(), model.NoticeStopped: o.now()}
					}
				}
			})
			notes := o.notes()
			require.Len(t, notes, c.want)
			for _, n := range notes {
				assert.Contains(t, n, "This is about "+noon().Format("2 January (UTC)"))
			}
		})
	}
}

// A review that was refused saw the limit first, and nobody asks again: its notice is
// given to the workflow, with a pause and without.
func TestBudget_ARefusedReviewLeavesTheNotice(t *testing.T) {
	for _, fails := range []string{failRead, failInsert, failAnswer} {
		t.Run(fails, func(t *testing.T) {
			o := newOffice(t, 12*time.Hour)
			o.env.RegisterDelayedCallback(func() {
				o.spends(0, 20.5)
				o.fails, o.reads = fails, -1 // MayReview reads them once more than a look
				err := o.svc.MayReview(o.ctx, o.project)
				require.ErrorContains(t, err, "20.50 of 20.00 USD")
				assert.NotContains(t, err.Error(), "was told")
			}, 5*time.Second)
			o.looks(func(look int) {
				if look == 3 {
					o.fails = ""
				}
			})
			o.wantNotes(reviewsStopped)
			require.ErrorContains(t, o.svc.MayReview(o.ctx, o.project), "The owner was told")
			o.wantNotes(reviewsStopped)
		})
	}
}

// The other budget is used up before the note of a stop can be written: neither note
// says that the other work goes on.
func TestBudget_BothStopDuringARetry(t *testing.T) {
	for _, reviewsFirst := range []bool{true, false} {
		for _, fails := range []string{failRead, failInsert} {
			t.Run(map[bool]string{true: "reviews first, ", false: "work first, "}[reviewsFirst]+fails, func(t *testing.T) {
				o := newOffice(t, 12*time.Hour)
				first, second := func() { o.spends(0, 20.5) }, func() { o.spends(30.5, 20.5) }
				if !reviewsFirst {
					first, second = func() { o.spends(30.5, 0) }, func() { o.spends(30.5, 20.5) }
				}
				first()
				o.fails = fails
				o.looks(func(look int) {
					switch look {
					case 2:
						second()
					case 4:
						o.fails = ""
					}
				})
				notes := o.wantNotes(workStopped, reviewsStopped)
				assert.Contains(t, notes[workStopped], "Hosted reviews are stopped too.")
				assert.Contains(t, notes[reviewsStopped], "The orchestrator is stopped too.")
				for _, n := range notes {
					assert.Contains(t, n, "Today: orchestrator and its runs 30.50 USD, reviews 20.50 USD.")
				}
			})
		}
	}
}
