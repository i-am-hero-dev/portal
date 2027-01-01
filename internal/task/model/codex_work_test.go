package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWorkedByCodex(t *testing.T) {
	for name, c := range map[string]struct {
		task     Task
		comments []*Comment
		want     bool
	}{
		"nobody":             {},
		"a Claude session":   {task: Task{ClaimLog: []ClaimEvent{{Action: ClaimActionClaimed, ByID: "tok#5-1", ByName: "agent"}}}},
		"holds it now":       {task: Task{Claim: &Claim{ActorID: "tok#codex-1"}}, want: true},
		"held it once":       {task: Task{ClaimStarts: []ClaimStart{{ByID: "tok#codex-1"}}}, want: true},
		"by its client name": {task: Task{ClaimLog: []ClaimEvent{{Action: ClaimActionClaimed, ByID: "tok", ByName: "Codex laptop"}}}, want: true},
		"only released it":   {task: Task{ClaimLog: []ClaimEvent{{Action: ClaimActionReleased, ByID: "tok", ByName: "Codex"}}}},
		"moved it to review": {task: Task{StatusHistory: []StatusChange{{To: StatusReview, ChangedBy: "tok", ActorName: "Codex"}}}, want: true},
		"handed it over":     {comments: []*Comment{{AuthorID: "tok", Report: &Report{State: ReportReadyForReview, HolderID: "tok#codex-1"}}}, want: true},
		"only reviewed it":   {comments: []*Comment{{AuthorID: "tok#codex-1", Review: &Review{Verdict: ReviewBack}}}},
	} {
		assert.Equal(t, c.want, WorkedByCodex(&c.task, c.comments), name)
	}
}
