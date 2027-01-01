package model

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Whatever happens to the record, the end of the wait is the one that somebody sees who
// asks CommitLive after every save.
func TestDelivery_WaitOver_AnyOrder(t *testing.T) {
	shared := strings.Repeat("c", 9)
	shas := []string{shared + strings.Repeat("1", 31), shared + strings.Repeat("2", 31), shaOf("d"), shaOf("e")}
	for seed := range uint64(3000) {
		rnd := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec // a test that can be repeated
		d, ref, now := &Delivery{PRs: []PR{{Repo: stateRepo, Number: 7, State: PROpen}, {Repo: stateRepo, Number: 8, State: PROpen}}}, shas[0], hour(0)
		if seed%2 == 0 {
			ref = shared
		}
		var until *time.Time
		if seed%3 != 0 {
			u := now.Add(time.Duration(rnd.IntN(12)) * time.Millisecond)
			until = &u
		}
		var want, from time.Time
		waited := false
		over := func(end time.Time) {
			if until != nil && !from.Before(*until) {
				return
			}
			if until != nil && end.After(*until) {
				end = *until
			}
			if end.After(want) {
				want = end
			}
		}
		var did []string
		var cut time.Time // an end up to here may be forgotten
		others := 0
		for range 12 {
			now = now.Add(time.Duration(rnd.IntN(4)) * 400 * time.Microsecond)
			at := now.Truncate(time.Millisecond)
			sha, op := shas[rnd.IntN(len(shas))], rnd.IntN(5)
			d.save(now, func() {
				switch op {
				case 0:
					d.push(sha, now)
				case 1:
					d.PRs[0].HeadSHA = sha
				case 2:
					d.PRs[0].State, d.PRs[0].MergeSHA = PRMerged, sha
				case 3:
					d.release(sha, now)
				case 4:
					d.DropDeploy(EnvProduction, map[string]bool{sha: true}, now)
				}
			})
			did = append(did, fmt.Sprintf("%d %s", op, sha[8:11]))
			live, known := d.CommitLive(ref)
			waits := known && !live
			if waits && !waited {
				from = at
			} else if waited && !waits {
				over(at)
			}
			waited = waits
			if seed/6%20 == 0 && rnd.IntN(4) == 0 { // so many others that lines are cut
				cut = want
				for range maxPastStates {
					others++
					d.save(now, func() { d.PRs[1].HeadSHA = numbered(others) })
				}
			}
		}
		if waited && until != nil {
			over(*until)
		}
		if got := d.WaitOver(ref, until); got.IsZero() && !want.After(cut) {
			continue
		}
		require.Equal(t, want, d.WaitOver(ref, until), "seed %d: %v", seed, did)
	}
}
