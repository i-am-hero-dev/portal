package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// The sessions of a machine share one token and its name. Only the one that held
// the claim may not change the scenarios; where a session is not named, the token
// stands for all of them.
func TestScenarioGuard_BySession(t *testing.T) {
	const work, author = "tok#7-100-5", "tok#7-200-6"
	for name, tc := range map[string]struct {
		claimed, created, who string
		refused               bool
	}{
		"the session that claimed":                    {work, author, work, true},
		"another session of the key":                  {work, "", "tok#7-300-1", false},
		"the author, never claimed":                   {work, author, author, false},
		"the author, who claimed too":                 {author, author, author, true},
		"the holder after a reconnect":                {work, author, "new#7-100-5", true},
		"the holder after the plugin was updated":     {"tok#7-100", author, work, true},
		"the holder without the start mark":           {work, author, "tok#7-100", true},
		"the caller names no session":                 {work, author, "tok", true},
		"the claim names no session":                  {"tok", author, "tok#7-300-1", true},
		"the author, and the claim names no session":  {"tok", author, author, false},
		"the author and the holder without a session": {"tok", "tok", "tok", true},
		"another process with the pid of the holder":  {work, author, "tok#7-100-9", false},
	} {
		for _, live := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				now := utc.Now()
				tk := &model.Task{ID: bson.NewObjectID(), Scenarios: []model.Scenario{{ID: "S1", Text: scenA, Tag: "manual"}}, ScenarioSeq: 1}
				if tc.created != "" {
					tk.CreatedBy = &model.Creator{ID: tc.created, Type: "agent", Name: "Claude"}
				}
				if live {
					tk.Claim = &model.Claim{ActorID: tc.claimed, ActorType: "agent", ActorName: "Claude", ExpiresAt: now.Add(time.Hour)}
				} else { // released since
					tk.ClaimLog = []model.ClaimEvent{{Action: model.ClaimActionClaimed, ByID: tc.claimed, ByType: "agent", ByName: "Claude", At: now.Add(-time.Hour)}}
				}
				svc, _ := newScenarioFixture(t, tk)
				ctx := actor.Set(testCtx(), actor.Actor{ID: tc.who, Type: actor.TypeAgent, Name: "Claude"})
				_, err := svc.SetScenarios(ctx, tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: scenB}})
				if tc.refused {
					requireForbidden(t, err, "S1 would change")
					return
				}
				require.NoError(t, err)
			})
		}
	}
}

// The claims are read from the record that is never cut, so a long or incomplete
// claim log does not free a holder. Only a new work cycle does, once its claim ended.
func TestScenarioGuard_ReadsEveryClaimOfTheCycle(t *testing.T) {
	now := utc.Now()
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	worker := actor.Actor{ID: "tok#7-200-6", Type: actor.TypeAgent, Name: "Claude"}
	started := func(m int) []model.ClaimStart {
		return []model.ClaimStart{{ByID: worker.ID, ByType: "agent", ByName: "Claude", At: ago(m)}}
	}
	ended := func(m, changes int) []model.ClaimStart { // how many status changes came before its end
		c := started(m)
		c[0].EndedAfter = &changes
		return c
	}
	other := model.ClaimStart{ByID: "tok#7-300-7", ByType: "agent", ByName: "Claude", At: ago(10)}
	released := func(m int) []model.ClaimEvent {
		return []model.ClaimEvent{{Action: model.ClaimActionReleased, ByID: worker.ID, ByType: "agent", HolderID: worker.ID, At: ago(m)}}
	}
	claimed := func(m int) []model.ClaimEvent {
		return []model.ClaimEvent{{Action: model.ClaimActionClaimed, ByID: worker.ID, ByType: "agent", ByName: "Claude", At: ago(m)}}
	}
	unnamed := func(c []model.ClaimStart) []model.ClaimStart { // a record from before type and name were stored
		c[0].ByType, c[0].ByName = "", ""
		return c
	}
	othersEnded := ended(20, 0)
	othersEnded[0].ByID = other.ByID
	nameless := actor.Actor{ID: "new", Type: actor.TypeAgent, Name: "Claude"}
	reset := []model.StatusChange{{From: model.StatusReview, To: model.StatusTodo, ActorType: "user", ChangedAt: ago(30)}}
	claim := func(m, end int) *model.Claim {
		return &model.Claim{ActorID: worker.ID, ActorType: "agent", ActorName: "Claude", ClaimedAt: ago(m), ExpiresAt: ago(end)}
	}
	for name, tc := range map[string]struct {
		task model.Task
		who  actor.Actor
		held bool
	}{
		"the log has nothing of the claim":          {model.Task{ClaimStarts: append(started(60), other)}, worker, true},
		"another session of the key":                {model.Task{ClaimStarts: started(60)}, actor.Actor{ID: "tok#7-300-7", Type: actor.TypeAgent, Name: "Claude"}, false},
		"a caller without a session, by its name":   {model.Task{ClaimStarts: started(60)}, actor.Actor{ID: "new", Type: actor.TypeAgent, Name: "Claude"}, true},
		"released before a new cycle":               {model.Task{ClaimStarts: ended(60, 0), StatusHistory: reset}, worker, false},
		"held into a new cycle, then released":      {model.Task{ClaimStarts: ended(60, 1), StatusHistory: reset}, worker, true},
		"the same, somebody else's release between": {model.Task{ClaimStarts: ended(60, 1), ClaimLog: released(40), StatusHistory: reset}, worker, true},
		"released before it, the clocks disagree":   {model.Task{ClaimStarts: ended(20, 0), ClaimLog: claimed(20), StatusHistory: reset}, worker, false},
		"released before it, all in one moment":     {model.Task{ClaimStarts: ended(30, 0), ClaimLog: claimed(30), StatusHistory: reset}, worker, false},
		"claimed after it, all in one moment":       {model.Task{ClaimStarts: ended(30, 1), ClaimLog: claimed(30), StatusHistory: reset}, worker, true},
		"two claims in the log, one has a record":   {model.Task{ClaimStarts: ended(20, 0), ClaimLog: append(claimed(20), claimed(10)...), StatusHistory: reset}, worker, true},
		"only the log has it, in the new cycle":     {model.Task{ClaimLog: claimed(20), StatusHistory: reset}, worker, true},
		"only the log has it, before the new cycle": {model.Task{ClaimLog: claimed(60), StatusHistory: reset}, worker, false},
		"the log has the name, the record does not": {model.Task{ClaimStarts: unnamed(started(20)), ClaimLog: claimed(20), StatusHistory: reset}, nameless, true},
		"the same, held into the new cycle":         {model.Task{ClaimStarts: unnamed(ended(60, 1)), ClaimLog: claimed(60), StatusHistory: reset}, nameless, true},
		"the record of that moment is another's":    {model.Task{ClaimStarts: othersEnded, ClaimLog: claimed(20), StatusHistory: reset}, worker, true},
		"the same, released before the new cycle":   {model.Task{ClaimStarts: unnamed(ended(20, 0)), ClaimLog: claimed(20), StatusHistory: reset}, nameless, false},
		"released, and no new cycle since":          {model.Task{ClaimStarts: ended(60, 0)}, worker, true},
		"held into it, the next claim began before": {model.Task{ClaimStarts: append(ended(60, 1), model.ClaimStart{ByID: other.ByID, At: ago(40)}), StatusHistory: reset}, worker, true},
		"no end is stored, only the log has one":    {model.Task{ClaimStarts: started(60), ClaimLog: released(40), StatusHistory: reset}, worker, true},
		"held into a new cycle, still held":         {model.Task{ClaimStarts: started(60), Claim: claim(60, -60), StatusHistory: reset}, worker, true},
		"expired before a new cycle":                {model.Task{ClaimStarts: started(60), Claim: claim(60, 45), StatusHistory: reset}, worker, false},
		"no release known, then somebody else":      {model.Task{ClaimStarts: append(started(60), other), StatusHistory: reset}, worker, true},
		"an earlier claim of the cycle before that": {model.Task{ClaimStarts: append(started(60), model.ClaimStart{ByID: other.ByID, At: ago(50)}), StatusHistory: reset}, worker, false},
		"claimed in the new cycle":                  {model.Task{ClaimStarts: started(20), StatusHistory: reset}, worker, true},
	} {
		t.Run(name, func(t *testing.T) { require.Equal(t, tc.held, heldClaimThisCycle(&tc.task, tc.who)) })
	}
}
