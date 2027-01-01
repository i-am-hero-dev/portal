package reaction_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reaction"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The session may have been dead for long, and another one made the commit.
func TestAuthors_AReleaseBySomebodyElse(t *testing.T) {
	c := claim(codex, clock(3, 0, 0), clock(3, 40, 0))
	h := held{claims: []taskmodel.ClaimSpan{c}}
	got, err := h.authors(t, clock(3, 30, 0))
	require.NoError(t, err)
	assert.Equal(t, []string{"codex"}, got.Main)
	h.claims[0].Own = false
	_, err = h.authors(t, clock(3, 30, 0))
	require.ErrorIs(t, err, reaction.ErrAuthorUnknown)
	h.usage = []eventmodel.SessionUsage{used(codex, said(clock(3, 0, 0), "gpt-6.3-astra"), said(clock(3, 29, 0), "gpt-6.3-astra"), said(clock(3, 45, 0), "gpt-6.3-astra"))}
	h.usage[0].Known = false
	_, err = h.authors(t, clock(3, 30, 0))
	require.ErrorIs(t, err, reaction.ErrAuthorUnknown, "usage that is not whole shows nothing")
	h.usage[0].Known = true
	_, err = h.authors(t, clock(3, 30, 0))
	require.NoError(t, err, "its answers show that it worked")
	h.usage = []eventmodel.SessionUsage{used(codex, said(clock(3, 0, 0), ""), said(clock(3, 29, 0), ""), said(clock(3, 45, 0), ""))}
	_, err = h.authors(t, clock(3, 30, 0))
	require.NoError(t, err, "answers of whole usage count also with no model")
}

// The place of a claim in the log does not say whether it proves a commit.
func TestAuthors_AForeignReleaseBeforeAnOwnOne(t *testing.T) {
	foreign, own := claim(codex, clock(2, 0, 0), clock(2, 40, 0)), claim(codex, clock(3, 0, 0), clock(3, 40, 0))
	foreign.Own = false
	h := held{claims: []taskmodel.ClaimSpan{foreign, own}}
	_, err := h.authors(t, clock(2, 30, 0))
	require.ErrorIs(t, err, reaction.ErrAuthorUnknown)
	_, err = h.authors(t, clock(3, 30, 0))
	require.NoError(t, err)
}

func TestAuthors_ACodexClaimWithoutASession(t *testing.T) {
	nameless := taskmodel.ClaimSpan{ActorID: "tok", From: clock(2, 0, 0), To: clock(2, 40, 0), Codex: true, Own: true}
	h := held{
		claims: []taskmodel.ClaimSpan{nameless, claim(claude, clock(3, 0, 0), clock(3, 40, 0))},
		usage:  []eventmodel.SessionUsage{used(claude, said(clock(3, 0, 0), opus), said(clock(3, 29, 0), opus), said(clock(3, 45, 0), opus))},
	}
	got, err := h.authors(t, clock(3, 30, 0))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"codex", opus}, got.Main)
	_, err = h.authors(t, clock(2, 30, 0))
	require.ErrorIs(t, err, reaction.ErrAuthorUnknown, "it does not prove a commit")
}

// A process keeps its claims when it starts a new session, maybe on another model.
func TestAuthors_ANewSessionUnderTheSameClaim(t *testing.T) {
	h := held{
		claims: []taskmodel.ClaimSpan{claim(claude, clock(3, 0, 0), clock(3, 40, 0))}, next: "s2",
		usage: []eventmodel.SessionUsage{
			used(claude, said(clock(3, 0, 0), opus), said(clock(3, 29, 0), opus), said(clock(3, 45, 0), opus)),
			used("s2", said(clock(3, 30, 0), sonnet), said(clock(3, 45, 0), sonnet)),
		},
	}
	got, err := h.authors(t, clock(3, 31, 0))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{opus, sonnet}, got.Main)
}

// Opus claims, the process goes on with Sonnet, and a third session releases: neither end
// of the claim shows Sonnet, which worked on it all the same.
func TestAuthors_ASessionOnlyBetweenTheEndsOfAClaim(t *testing.T) {
	h := held{
		claims: []taskmodel.ClaimSpan{claim(claude, clock(3, 0, 0), clock(3, 40, 0))}, next: "s3", between: []string{claude, "s2", "s3"},
		usage: []eventmodel.SessionUsage{
			used(claude, said(clock(3, 0, 0), opus), said(clock(3, 9, 0), opus), said(clock(3, 45, 0), opus)),
			used("s2", said(clock(3, 10, 0), sonnet), said(clock(3, 20, 0), sonnet), said(clock(3, 45, 0), sonnet)),
			used("s3", said(clock(3, 30, 0), fable), said(clock(3, 45, 0), fable)),
		},
	}
	got, err := h.authors(t, clock(3, 31, 0))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{opus, sonnet, fable}, got.Main)

	h.usage = []eventmodel.SessionUsage{h.usage[0], h.usage[2]}
	_, err = h.authors(t, clock(3, 31, 0))
	require.ErrorIs(t, err, reaction.ErrAuthorUnknown, "its model cannot be told")
}

// A session opened by /clear and left at once never uploads usage: it is not waited for.
func TestAuthors_AnIdleSessionBetweenIsNotCounted(t *testing.T) {
	h := held{
		claims: []taskmodel.ClaimSpan{claim(claude, clock(3, 0, 0), clock(3, 40, 0))}, between: []string{"s2"}, idle: []string{"s2"},
		usage: []eventmodel.SessionUsage{used(claude, said(clock(3, 0, 0), opus), said(clock(3, 29, 0), opus), said(clock(3, 45, 0), opus))},
	}
	got, err := h.authors(t, clock(3, 30, 0))
	require.NoError(t, err)
	assert.Equal(t, []string{opus}, got.Main)
}

// A session between the ends says nothing about who made the commit, also with all its usage
// or, for Codex, part of it.
func TestAuthors_ASessionBetweenDoesNotProveTheCommit(t *testing.T) {
	ends := used(claude, said(clock(3, 0, 0), opus), said(clock(3, 5, 0), opus), said(clock(3, 45, 0), opus))
	partly := used(codex, said(clock(3, 29, 0), "gpt-6.3-astra"))
	partly.Through = nil
	for name, tc := range map[string]struct {
		id    string
		usage []eventmodel.SessionUsage
	}{
		"no usage":            {codex, nil},
		"all of its usage":    {"s2", []eventmodel.SessionUsage{used("s2", said(clock(3, 29, 0), sonnet), said(clock(3, 45, 0), sonnet))}},
		"part of Codex usage": {codex, []eventmodel.SessionUsage{partly}},
	} {
		t.Run(name, func(t *testing.T) {
			h := held{claims: []taskmodel.ClaimSpan{claim(claude, clock(3, 0, 0), clock(3, 40, 0))}, between: []string{tc.id}}
			h.claims[0].Own = false
			h.usage = append([]eventmodel.SessionUsage{ends}, tc.usage...)
			_, err := h.authors(t, clock(3, 30, 0))
			require.ErrorIs(t, err, reaction.ErrAuthorUnknown)
		})
	}
}

// A report of the session between still counts all it did before: the claim is no interval of it.
func TestAuthors_AReportOfTheSessionBetween(t *testing.T) {
	h := held{
		claims: []taskmodel.ClaimSpan{claim(claude, clock(3, 0, 0), clock(3, 40, 0))}, between: []string{"codex-1"},
		by: []reaction.Reporter{{ID: "tok#" + codex, At: clock(3, 20, 0)}},
		usage: []eventmodel.SessionUsage{
			used(claude, said(clock(3, 0, 0), opus), said(clock(3, 29, 0), opus), said(clock(3, 45, 0), opus)),
			used(codex, said(clock(2, 0, 0), "gpt-6.3-astra"), said(clock(3, 10, 0), "gpt-6.3-nova"), said(clock(3, 45, 0), "gpt-6.3-nova")),
		},
	}
	got, err := h.authors(t, clock(3, 30, 0))
	require.NoError(t, err)
	assert.Contains(t, got.Main, "gpt-6.3-astra", "answered before the claim")
}

// The claim does not end the open interval of the one session that held the task: what it did
// after its last upload still has to be there.
func TestAuthors_ASessionBetweenDoesNotEndAnOpenInterval(t *testing.T) {
	h := held{
		intervals: []eventmodel.Interval{{SessionID: claude, From: clock(2, 0, 0)}},
		claims:    []taskmodel.ClaimSpan{claim(claude, clock(3, 0, 0), clock(3, 40, 0))}, between: []string{"s2"},
		usage: []eventmodel.SessionUsage{
			used(claude, said(clock(2, 0, 0), opus), said(clock(3, 29, 0), opus), said(clock(3, 45, 0), opus)),
			used("s2", said(clock(3, 30, 0), sonnet), said(clock(3, 45, 0), sonnet)),
		},
	}
	_, err := h.authors(t, clock(3, 30, 0))
	require.ErrorIs(t, err, reaction.ErrAuthorUnknown, "it may have worked on until the review was asked for")
}

// A run claims too, and tells its models itself: no session is looked for.
func TestAuthors_AClaimOfARun(t *testing.T) {
	machine := bson.NewObjectID()
	h := held{
		claims: []taskmodel.ClaimSpan{{ActorID: machine.Hex(), Codex: true, From: clock(3, 0, 0), To: clock(3, 40, 0), Own: true}},
		runs: []*runnermodel.Run{{
			ID: bson.NewObjectIDFromTimestamp(clock(3, 0, 0)), UpdatedAt: clock(3, 40, 0), RunnerID: &machine, Mode: runnermodel.ModeAuto,
			Steps: []runnermodel.RunStep{{Name: "agent", Status: runnermodel.StepOK, Models: []runnermodel.StepModel{{Model: opus}}}},
		}},
	}
	got, err := h.authors(t, clock(3, 30, 0))
	require.NoError(t, err)
	assert.Equal(t, []string{opus}, got.Main)
}
