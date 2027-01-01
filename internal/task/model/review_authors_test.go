package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestAuthors(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 12, 1, 10, m, 0, 0, time.UTC) }
	claimed := func(m int, id string) ClaimEvent {
		return ClaimEvent{Action: ClaimActionClaimed, ByID: id, At: at(m)}
	}
	released := func(m int) ClaimEvent { return ClaimEvent{Action: ClaimActionReleased, At: at(m)} }
	handed := func(m int, id string) *Comment {
		return &Comment{AuthorID: id, CreatedAt: at(m), Report: &Report{State: ReportReadyForReview}}
	}
	verdict := func(m int, id, v string) *Comment {
		return &Comment{AuthorID: id, CreatedAt: at(m), Review: &Review{Verdict: v}}
	}
	unknownBack := verdict(3, "x", ReviewBack)
	unknownBack.Review.ReviewerUnknown = true
	aside := verdict(3, "x", ReviewBack)
	aside.Review.SetAside()
	merged := handed(2, "z")
	merged.MergedFrom = "DEMO-9"

	for name, c := range map[string]struct {
		claim    *Claim
		starts   []ClaimStart
		log      []ClaimEvent
		comments []*Comment
		want     []string
	}{
		"nobody": {},
		"a back that was set aside starts no round": {
			comments: []*Comment{handed(1, "a"), aside, handed(4, "b")}, want: []string{"a", "b"},
		},
		"every claim and hand-over counts": {
			log: []ClaimEvent{claimed(1, "a"), released(2), claimed(3, "b")}, comments: []*Comment{handed(4, "c")}, want: []string{"a", "b", "c"},
		},
		"an interim note is no hand-over": {
			comments: []*Comment{{AuthorID: "a", CreatedAt: at(1), Report: &Report{State: ReportWorking}}},
		},
		"a back starts a new round": {
			log: []ClaimEvent{claimed(1, "a"), released(2), claimed(4, "b")}, comments: []*Comment{verdict(3, "r", ReviewBack)}, want: []string{"b"},
		},
		"until somebody works again the refused work is judged": {
			log: []ClaimEvent{claimed(1, "a"), released(2)}, comments: []*Comment{verdict(3, "r", ReviewBack)}, want: []string{"a"},
		},
		"who holds the task over the back goes on": {
			log: []ClaimEvent{claimed(1, "a")}, comments: []*Comment{verdict(3, "r", ReviewBack)}, want: []string{"a"},
		},
		"who fixed it under the claim held over the back stays when another takes over": {
			log: []ClaimEvent{claimed(1, "a"), released(4), claimed(5, "b")}, comments: []*Comment{handed(2, "a"), verdict(3, "r", ReviewBack)}, want: []string{"a", "b"},
		},
		"a merged hand-over after the back is no new round": {
			comments: []*Comment{handed(1, "a"), verdict(2, "r", ReviewBack), {AuthorID: "c", CreatedAt: at(3), MergedFrom: "DEMO-9", Report: &Report{State: ReportReadyForReview}}}, want: []string{"a", "c"},
		},
		"the author's own back starts none": {
			log: []ClaimEvent{claimed(1, "a"), released(2)}, comments: []*Comment{verdict(3, "a", ReviewBack)}, want: []string{"a"},
		},
		"nor does one of an unknown reviewer": {
			log: []ClaimEvent{claimed(1, "a"), released(2)}, comments: []*Comment{unknownBack}, want: []string{"a"},
		},
		"nor an ok": {
			log: []ClaimEvent{claimed(1, "a"), released(2)}, comments: []*Comment{verdict(3, "r", ReviewOK)}, want: []string{"a"},
		},
		"comments come in any order": {
			comments: []*Comment{handed(4, "b"), verdict(3, "r", ReviewBack), handed(1, "a")}, want: []string{"b"},
		},
		"a claim the log lost": {
			starts: []ClaimStart{{ByID: "a", At: at(1)}, {ByID: "b", At: at(3)}}, log: []ClaimEvent{claimed(3, "b"), released(4)}, want: []string{"a", "b"},
		},
		"a claim the log lost, of the round before": {
			starts: []ClaimStart{{ByID: "a", At: at(1)}, {ByID: "b", At: at(4)}}, log: []ClaimEvent{released(2), claimed(4, "b")}, comments: []*Comment{verdict(3, "r", ReviewBack)}, want: []string{"b"},
		},
		"a release in the same moment ends the claim": {
			starts: []ClaimStart{{ByID: "a", At: at(1)}, {ByID: "b", At: at(4)}}, log: []ClaimEvent{claimed(1, "a"), released(1), claimed(4, "b")}, comments: []*Comment{verdict(3, "r", ReviewBack)}, want: []string{"b"},
		},
		"a claim older than the log": {claim: &Claim{ActorID: "a", ClaimedAt: at(1)}, want: []string{"a"}},
		"a hand-over without a session is of the one that held the claim": {
			comments: []*Comment{{AuthorID: "tok", CreatedAt: at(1), Report: &Report{State: ReportReadyForReview, HolderID: "tok#codex-1"}}}, want: []string{"tok#codex-1"},
		},
		"a hand-over that a merge brought": {comments: []*Comment{merged}, want: []string{"z"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := Authors(&Task{Claim: c.claim, ClaimLog: c.log, ClaimStarts: c.starts}, c.comments, func(a, b string) bool { return a == b })
			assert.ElementsMatch(t, c.want, got)
		})
	}
}

func TestClaim_NamelessHolder(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	held := func(id string, left time.Duration) *Claim { return &Claim{ActorID: id, ExpiresAt: now.Add(left)} }
	for name, c := range map[string]struct {
		claim    *Claim
		id, want string
	}{
		"a session of the token":                {held("tok#codex-1", time.Hour), "tok", "tok#codex-1"},
		"nobody holds it":                       {nil, "tok", ""},
		"the claim had run out":                 {held("tok#codex-1", -time.Minute), "tok", ""},
		"another token":                         {held("tok#codex-1", time.Hour), "key", ""},
		"the holder names itself in every call": {held("tok#7-100-5", time.Hour), "tok", ""},
		"the caller names itself":               {held("tok#codex-1", time.Hour), "tok#codex-1", ""},
		"the claim was taken without a session": {held("tok", time.Hour), "tok", ""},
	} {
		assert.Equal(t, c.want, c.claim.NamelessHolder(c.id, now), name)
	}
}
