package refresh_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/utc"
)

// buried is main with the reviewed commit a and 60 commits after it that wait.
func buried() (records, *mainBranch) {
	r, gh := released(ok("DEMO-1", "a"))
	gh.add("a", "feat: one (DEMO-1)")
	for i := range 60 {
		gh.addSHA(fmt.Sprintf("%040x", i+1), "feat: two (DEMO-2)")
	}
	return r, gh
}

func note(commit string) model.CheckNote { return model.CheckNote{SHA: commit, At: utc.Now()} }

// runsAgain is the webhook of a finished check of a, and the note that the storage keeps.
func runsAgain(t *testing.T, r *records, check string) {
	t.Helper()
	s := newSite(t, *r)
	s.all.EXPECT().CheckFinished(mock.Anything, "acme/app", sha("a"), check).Return(true, nil).Once()
	s.svc.Checked(alice(), "Acme/App", sha("a"), check)
	assert.Equal(t, []string{"acme/app"}, s.started)
	r.line.CheckNotes = []model.CheckNote{note(sha("a"))}
}

// Main moves on by 60 commits while a review holds them: the commit before them
// stays the candidate, also when it was never read before.
func TestRelease_AClearedCommitStaysTheCandidate(t *testing.T) {
	for name, readBefore := range map[string]bool{"read as the head": true, "first read now": false} {
		t.Run(name, func(t *testing.T) {
			r, gh := released(ok("DEMO-1", "a"))
			gh.add("a", "feat: one (DEMO-1)")
			if readBefore {
				got, _ := reread(t, &r, gh)
				assert.Equal(t, "a", got)
			}
			for i := range 60 {
				gh.addSHA(fmt.Sprintf("%040x", i+1), "feat: two (DEMO-2)")
			}
			gh.checked = nil
			got, a := reread(t, &r, gh)
			assert.Equal(t, "a", got)
			assert.Equal(t, release.ReasonNoReview, a.Blocked.Reason)
			assert.Nil(t, a.Checks)
			want := 60 // the later ones, each for the first time
			if !readBefore {
				want = 61
			}
			assert.Len(t, gh.checked, want)
		})
	}
}

// A check of an old commit runs again: what it ends with decides, at once.
func TestRelease_AnOldCheckRunsAgain(t *testing.T) {
	r, gh := buried()
	got, _ := reread(t, &r, gh)
	assert.Equal(t, "a", got)
	for _, end := range []struct{ conclusion, candidate string }{{"failure", ""}, {"success", "a"}} {
		gh.checks[sha("a")] = []model.Check{passed("tests", end.conclusion)}
		runsAgain(t, &r, "tests")
		offers(t, r, "") // the read is still to come, or fails
		got, _ = reread(t, &r, gh)
		assert.Equal(t, end.candidate, got)
	}
}

// A check that becomes required may have run again while nobody required it.
func TestRelease_ANewRequiredCheckIsReadAgain(t *testing.T) {
	r, gh := buried()
	gh.checks[sha("a")] = []model.Check{passed("tests", "success"), passed("e2e", "success")}
	got, _ := reread(t, &r, gh)
	assert.Equal(t, "a", got)

	// The same names again ask for nothing: the storage notes no time.
	s := newSite(t, r)
	s.lines.EXPECT().SetChecks(mock.Anything, project, []string{"tests"}, "").Return(nil).Once()
	_, err := s.svc.SetChecks(alice(), project, []string{"tests"})
	require.NoError(t, err)
	offers(t, r, "a")

	gh.checks[sha("a")] = []model.Check{passed("tests", "success"), passed("e2e", "failure")}
	s = newSite(t, r)
	s.all.EXPECT().CheckFinished(mock.Anything, "acme/app", sha("a"), "e2e").Return(false, nil).Once()
	s.svc.Checked(alice(), "Acme/App", sha("a"), "e2e")
	s.lines.EXPECT().SetChecks(mock.Anything, project, []string{"tests", "e2e"}, "").Return(nil).Once()
	_, err = s.svc.SetChecks(alice(), project, []string{"tests", "e2e"})
	require.NoError(t, err)
	r.line.Checks, r.line.ChecksAddedAt = []string{"tests", "e2e"}, utc.Now()
	offers(t, r, "")
	got, _ = reread(t, &r, gh)
	assert.Empty(t, got)
	gh.checks[sha("a")] = []model.Check{passed("tests", "success"), passed("e2e", "success")}
	runsAgain(t, &r, "e2e")
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "a", got)
}

// Checks of other commits finish many times before the read: the note of an old commit
// is still among the 61, so it is asked for again.
func TestRelease_ManyChecksBeforeTheRead(t *testing.T) {
	r, gh := buried()
	got, _ := reread(t, &r, gh)
	assert.Equal(t, "a", got)
	gh.checks[sha("a")] = []model.Check{passed("tests", "failure")}
	runsAgain(t, &r, "tests")
	for i := range 60 {
		r.line.CheckNotes = append(r.line.CheckNotes, note(fmt.Sprintf("%040x", i+1)))
	}
	offers(t, r, "")
	got, _ = reread(t, &r, gh)
	assert.Empty(t, got)
}

// More commits than there is room for: what was read before the dropped note
// does not count, whichever commit it was about, until it is read again.
func TestRelease_ADroppedCheckNote(t *testing.T) {
	r, gh := buried()
	gh.pushed = append(gh.pushed[:1], gh.pushed[2:]...) // pushed below the head: one commit more than heads
	got, _ := reread(t, &r, gh)
	assert.Equal(t, "a", got)

	gh.checks[sha("a")] = []model.Check{passed("tests", "failure")}
	r.line.NotesLostAt = utc.Now() // the note of a was the one that was dropped
	for i := range model.MaxCheckNotes {
		r.line.CheckNotes = append(r.line.CheckNotes, note(fmt.Sprintf("%040x", i+1)))
	}
	assert.True(t, r.line.WasHead(sha("a")))
	offers(t, r, "")
	got, _ = reread(t, &r, gh)
	assert.Empty(t, got)
	gh.checks[sha("a")] = []model.Check{passed("tests", "success")}
	runsAgain(t, &r, "tests")
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "a", got)
}
