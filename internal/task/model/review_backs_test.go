package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestVerdictsNow(t *testing.T) {
	report := &Comment{Report: &Report{Commits: []CommitRef{{SHA: "b2b2b2b2"}}}}
	say := func(sha string) *Comment { return &Comment{Review: &Review{Verdict: ReviewBack, SHA: sha}} }
	list := []*Comment{say(""), say("a1a1a1a1"), say("b2b2b2b2"), report, say("")}
	assert.Equal(t, []*Comment{list[2], list[4]}, VerdictsNow(list, "b2b2b2b2"))
	assert.Equal(t, []*Comment{list[4]}, VerdictsNow(list, ""))
}

// Every stored verdict counts, also two that say the same; only the one being posted does not.
func TestReviewsBefore(t *testing.T) {
	said := func(author, summary, verdict string) *Comment {
		return &Comment{ID: bson.NewObjectID(), AuthorID: author, Review: &Review{Verdict: verdict, Summary: summary, SHA: "a1a1a1a1"}}
	}
	first, twin := said("alice", "read it", ReviewBack), said("alice", "read it", ReviewBack)
	report := &Comment{ID: bson.NewObjectID(), Report: &Report{Commits: []CommitRef{{SHA: "a1a1a1a1"}}}}
	list := []*Comment{report, first, twin}
	assert.Equal(t, 2, ReviewsBefore(list, bson.NilObjectID), "the same words twice are two reviews")
	assert.Equal(t, 1, ReviewsBefore(list, twin.ID), "a retry of one of them")
	assert.Equal(t, 2, ReviewsBefore(list, bson.NewObjectID()))
	check := said("reviewer", "no findings", ReviewOK)
	assert.Equal(t, 2, ReviewsBefore([]*Comment{first, check, check}, bson.NilObjectID), "a check run counts, once")
}

// A verdict that decides nothing, or is not about this task's work, is no review of it.
func TestReviewsBefore_WorkOfOthers(t *testing.T) {
	list := []*Comment{
		{Review: &Review{Verdict: ReviewBack, SHA: "a1a1a1a1", Foreign: true}},
		{Review: &Review{Verdict: ReviewOK, About: "b2b2b2b2"}},
		{Review: &Review{Verdict: ReviewOK, Late: true}},
		{Review: &Review{Verdict: ReviewOK, ReviewerUnknown: true}},
		{Review: &Review{Verdict: ReviewBack}, MergedFrom: "DEMO-2"},
	}
	assert.Zero(t, ReviewsBefore(list, bson.NilObjectID))
}
