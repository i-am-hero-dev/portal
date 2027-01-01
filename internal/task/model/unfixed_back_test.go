package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestUnfixedBack(t *testing.T) {
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	at := func(minute int, c model.Comment) *model.Comment {
		c.ID, c.CreatedAt = bson.NewObjectID(), start.Add(time.Duration(minute)*time.Minute)
		return &c
	}
	refs := func(shas ...string) (out []model.CommitRef) {
		for _, s := range shas {
			out = append(out, model.CommitRef{SHA: s})
		}
		return out
	}
	report := func(minute int, shas ...string) *model.Comment {
		return at(minute, model.Comment{Report: &model.Report{State: model.ReportReadyForReview, Commits: refs(shas...)}})
	}
	verdict := func(minute int, r model.Review) *model.Comment { return at(minute, model.Comment{Review: &r}) }
	const old, fix = "aaaaaaa1", "bbbbbbb2"
	nothing := at(2, model.Comment{Report: &model.Report{State: model.ReportReadyForReview, NoCode: true}})
	back := verdict(1, model.Review{Verdict: model.ReviewBack, SHA: old})
	handed := []*model.Comment{report(0, old), back}
	for name, c := range map[string]struct {
		comments []*model.Comment
		heads    []string
		named    []model.CommitRef
		held     bool
	}{
		"the back and nothing since":            {comments: handed, held: true},
		"the same head":                         {comments: handed, heads: []string{old}, held: true},
		"the same commit named again":           {comments: handed, named: refs(old[:7]), held: true},
		"the same commit reported again":        {comments: append(handed[:2:2], report(2, old)), heads: []string{old}, held: true},
		"one of two pull requests still has":    {comments: handed, heads: []string{fix, old}, held: true},
		"the head moved":                        {comments: handed, heads: []string{fix}},
		"the fix named, its head stored":        {comments: handed, heads: []string{fix}, named: refs(fix)},
		"the fix reported since":                {comments: append(handed[:2:2], report(2, fix))},
		"an earlier commit named again":         {comments: append([]*model.Comment{report(-1, fix)}, handed...), named: refs(fix), held: true},
		"an ok after the back":                  {comments: append(handed[:2:2], verdict(2, model.Review{Verdict: model.ReviewOK, SHA: old}))},
		"a back that waits":                     {comments: []*model.Comment{verdict(1, model.Review{Verdict: model.ReviewBack, SHA: old, WaitsFor: &model.HeldReason{}})}},
		"a back that names no commit":           {comments: []*model.Comment{verdict(1, model.Review{Verdict: model.ReviewBack})}},
		"a back that came with a merge":         {comments: []*model.Comment{at(1, model.Comment{MergedFrom: "DEMO-2", Review: back.Review})}},
		"nothing to commit, pull request shut":  {comments: append(handed[:2:2], nothing)},
		"nothing to commit, pull request open":  {comments: append(handed[:2:2], nothing), heads: []string{old}, held: true},
		"an older commit named with the backed": {comments: handed, heads: []string{old}, named: refs(fix, old), held: true},
		"an older one reported, then the head":  {comments: append(handed[:2:2], report(2, fix)), heads: []string{old}, named: refs(old), held: true},
		"pushed over and reset to the backed":   {comments: append(handed[:2:2], report(2, fix)), heads: []string{old}, held: true},
		"the fix named before the push":         {comments: append(handed[:2:2], report(2, fix)), heads: []string{old}, named: refs(fix), held: true},
		"an older one alone":                    {comments: handed, heads: []string{old}, named: refs(fix), held: true},
		"the whole branch with the new head":    {comments: handed, heads: []string{fix}, named: refs(old, fix)},
		"no_code of a note, not of a hand-over": {comments: append(handed[:2:2], at(2, model.Comment{Report: &model.Report{State: model.ReportWorking, NoCode: true}})), held: true},
		"no_code of an earlier hand-over":       {comments: append(handed[:2:2], nothing, report(3, old)), held: true},
		"no comments":                           {},
	} {
		var next *model.Report
		if c.named != nil {
			next = &model.Report{State: model.ReportReadyForReview, Commits: c.named}
		}
		got, sha := model.UnfixedBack(c.comments, c.heads, next)
		assert.Equal(t, c.held, got != nil, name)
		if c.held {
			assert.Equal(t, old, sha, name)
		}
	}
}
