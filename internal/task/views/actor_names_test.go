package views

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The same actor reads the same in every place that names one: the comment
// list, the status history, the claim holder badge, the Agent tab and the
// activity feed (claims and status changes).
func TestActorNamesAgreeAcrossViews(t *testing.T) {
	now := utc.Now()
	tests := []struct {
		name        string
		typ, nm, id string
		want        string // history
		wantComment string
		wantClaim   string // claims have no owner-by-default: a typeless one is a legacy agent claim
	}{
		{"owner", "user", "", "tenant-1", "you", "you", "you"},
		{"named agent", "agent", "planner", "tok1", "planner", "planner", "planner"},
		{"unnamed agent", "agent", "", "tok1", "agent", "agent", "agent"},
		{"system", "system", "", "system", "system", "system", "system"},
		// Typeless: old web comments are the owner's; a status change from before
		// the actor type hides MCP agents too; a claim is a legacy agent claim.
		{"written before actors were recorded", "", "", "tenant-1", "unknown", "you", "agent"},
		{"other type, id only", "robot", "", "r1", "r1", "r1", "r1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Task page: comment author, history row, claim holder.
			c := &model.Comment{AuthorType: tt.typ, AuthorName: tt.nm, AuthorID: tt.id, Body: "x", Type: model.CommentProgress, CreatedAt: now}
			assert.Equal(t, tt.wantComment, Reader{ID: "tenant-1"}.author(c), "comment")

			sc := model.StatusChange{ActorType: tt.typ, ActorName: tt.nm, ChangedBy: tt.id, From: "todo", To: "in_progress", ChangedAt: now}
			if tt.typ == "system" {
				sc.ChangedBy = "system"
			}
			assert.Equal(t, tt.want, sc.By(), "status history")

			claim := &model.Claim{ActorType: tt.typ, ActorName: tt.nm, ActorID: tt.id, ClaimedAt: now, ExpiresAt: now.Add(1e9 * 3600)}
			task := &model.Task{Claim: claim}
			assert.Equal(t, tt.wantClaim, claim.HolderName(), "claim holder")
			assert.Equal(t, tt.wantClaim, claimHolder(task, now, Reader{ID: "tenant-1"}), "claim badge")
			assert.Equal(t, tt.wantClaim, BuildAgent(task, nil, now, Reader{ID: "tenant-1"}).Who, "agent tab")

			ev := model.ClaimEvent{Action: model.ClaimActionClaimed, ByType: tt.typ, ByName: tt.nm, ByID: tt.id, At: now}
			assert.Equal(t, tt.wantClaim, ev.Who(), "claim log")
		})
	}
}

// A release by a different unnamed agent still says whose claim it was:
// both read "agent", so the rows are told apart by id.
func TestActivity_ReleaseByAnotherUnnamedAgentNamesTheClaim(t *testing.T) {
	now := utc.Now()
	task := &model.Task{ClaimLog: []model.ClaimEvent{
		{Action: model.ClaimActionReleased, ByType: "agent", ByID: "tokB", Holder: "agent", HolderID: "tokA", At: now},
		{Action: model.ClaimActionReleased, ByType: "agent", ByID: "tokA", Holder: "agent", HolderID: "tokA", At: now},
	}}
	ev := appendStatusAndClaims(nil, task, Reader{})
	assert.Equal(t, "released the claim of agent", ev[0].Text)
	assert.Equal(t, "released", ev[1].Text, "releasing your own claim says nothing more")
}
