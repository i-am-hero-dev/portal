//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
)

func answerMap(list []*page.Answer) map[string]string {
	out := map[string]string{}
	for _, a := range list {
		out[a.FieldID] = a.Value
	}
	return out
}

func TestAnswerSet_OrphansNeedAReport(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	ctx := ctxFor(tid)
	p := taskPage(t, s, tid, bson.NewObjectID(), `<i data-field="budget"></i><i data-field="name"></i>`)
	require.NoError(t, s.SaveAnswer(ctx, p, "budget", "10"))
	require.NoError(t, s.SaveAnswer(ctx, p, "name", "acme"))
	v2, err := replaceWith(t, s, tid, p, "", `<i data-field="name"></i>`)
	require.NoError(t, err)
	read := func(p *page.Page) *page.AnswerSet {
		t.Helper()
		set, aerr := s.AnswerSet(ctx, p)
		require.NoError(t, aerr)
		return set
	}

	set := read(v2)
	assert.False(t, set.FieldsKnown)
	assert.Empty(t, set.Orphaned, "a page that reports no ids has no orphans")
	assert.Equal(t, map[string]string{"name": "acme"}, answerMap(set.Answers))

	require.NoError(t, s.ReportFields(ctx, v2, []string{"name"}))
	set = read(v2)
	assert.True(t, set.FieldsKnown)
	assert.Equal(t, map[string]string{"name": "acme"}, answerMap(set.Answers))
	assert.Equal(t, map[string]string{"budget": "10"}, answerMap(set.Orphaned))
	assert.Equal(t, 1, set.Orphaned[0].From)

	// The field is back in version 3, built by a script the copy cannot see.
	v3, err := replaceWith(t, s, tid, v2, "", `<i data-field="name"></i><script>add("bud"+"get")</script>`)
	require.NoError(t, err)
	require.NoError(t, s.ReportFields(ctx, v3, []string{"name", "budget"}))
	set = read(v3)
	assert.Empty(t, set.Orphaned)
	assert.Equal(t, map[string]string{"name": "acme", "budget": "10"}, answerMap(set.Answers))
	for _, a := range set.Answers {
		assert.Equal(t, 1, a.From, "%s was given on version 1, also after two replaces", a.FieldID)
	}

	// Cleared there: the older value does not come back.
	require.NoError(t, s.SaveAnswer(ctx, v3, "budget", ""))
	require.NoError(t, s.SaveAnswer(ctx, v3, "late", "x"), "a field added after the report")
	assert.Equal(t, map[string]string{"name": "acme", "budget": "", "late": "x"}, answerMap(read(v3).Answers))

	// An old version is read with its own answers, not with later ones.
	v1, err := v3.At(1)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"name": "acme", "budget": "10"}, answerMap(read(v1).Answers))

	other, err := s.AnswerSet(ctxFor(uniqueTenant()), v3)
	require.NoError(t, err)
	assert.Empty(t, append(other.Answers, other.Orphaned...), "another account reads nothing")

	_, err = s.Delete(ctx, p.ID.Hex())
	require.NoError(t, err)
	require.ErrorIs(t, s.ReportFields(ctx, v3, []string{"name"}), page.ErrNotFound)
	n, err := s.fieldColl().CountDocuments(context.Background(), bson.D{{Key: fieldPageID, Value: p.ID}})
	require.NoError(t, err)
	assert.Zero(t, n, "nothing of a deleted page stays")
}

func TestReportFields_Limits(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	many := make([]string, page.MaxFields+1)
	for i := range many {
		many[i] = "f"
	}
	for _, bad := range [][]string{nil, {}, {""}, {"a b"}, {"$set"}, many} {
		require.ErrorIs(t, s.ReportFields(ctxFor("A"), p, bad), page.ErrFields)
	}
	require.NoError(t, s.ReportFields(ctxFor("A"), p, many[:page.MaxFields]))
}
