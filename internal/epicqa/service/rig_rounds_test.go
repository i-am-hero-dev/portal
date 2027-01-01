package service_test

import (
	"strings"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/utc"
)

const (
	gone            = "its computer went away"
	contractChanged = "the contract of the epic or one of its subtasks changed during the round"
)

// walking is round 1 of the epic as it is now, stored and with its run.
func (d *desk) walking() *model.Round {
	d.t.Helper()
	roles, err := model.ParseProfile([]byte(twoRoles))
	require.NoError(d.t, err)
	return &model.Round{
		ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "alice", ProjectID: d.epic.ProjectID, EpicID: d.epic.ID, EpicKey: "DEMO-1", Number: 1, State: model.StateWalking,
		Contract: model.Freeze(d.epic, d.comments, d.subs), Repo: "acme/shop", SHA: first, Roles: roles, Walker: "claude-sonnet-5-6", RunID: bson.NewObjectID(), CreatedAt: utc.Now(),
	}
}

// checked is the round with an accepted result; the findings have their keys.
func checked(r *model.Round, state string, fs ...model.Finding) *model.Round {
	return with(r, func(c *model.Round) { c.State, c.Posted, c.Walked, c.Findings = state, true, walk(first).Walked, fs })
}

func notRun(r *model.Round, why string) *model.Round {
	return with(r, func(c *model.Round) { c.State, c.Reason = model.StateNotRun, why })
}

func stale(r *model.Round, why string) *model.Round {
	return with(r, func(c *model.Round) { c.State, c.Reason = model.StateStale, why })
}

func with(r *model.Round, change func(*model.Round)) *model.Round {
	c := *r
	change(&c)
	return &c
}

func found(kind, role, item, issue string) model.Finding {
	f := model.Finding{Kind: kind, Role: role, Step: "opened the list", Item: item, Issue: issue, What: "what was seen of " + issue, Evidence: "HTTP 200", Caught: "unsure"}
	if kind == model.KindGap {
		f.Question, f.Proposal = "Which order?", "By name."
	}
	return f
}

// keyed is the finding as it is stored.
func keyed(key string, f model.Finding) model.Finding {
	f.Key = key
	return f
}

func walk(sha string, fs ...model.Finding) *model.Result {
	return &model.Result{Commit: sha, Findings: fs, Walked: []model.Walked{{Role: "owner", Steps: []string{"signed in"}}, {Role: "member", Steps: []string{"signed in"}}}}
}

func mentions(s string, words ...string) (out []string) {
	for _, w := range words {
		if strings.Contains(s, w) {
			out = append(out, w)
		}
	}
	return out
}
