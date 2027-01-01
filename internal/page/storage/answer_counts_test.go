//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/mg"
)

func TestCountPageAnswers_OneCommandForFourCurrentVersions(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	taskID := bson.NewObjectID()
	pages := make([]*page.Page, 4)
	want := make(map[bson.ObjectID]int)
	for i := range pages {
		p := publish(t, s, taskID)
		pages[i] = p
		for j := range i {
			require.NoError(t, s.SaveAnswer(ctxFor("A"), p, string(rune('a'+j)), "value"))
		}
		if i > 0 {
			want[p.ID] = i
		}
	}
	p := pages[0]
	_, err := s.answerColl().InsertMany(ctxFor("A"), []any{
		page.Answer{TenantID: "B", TaskID: p.TaskID, PageID: p.ID, Version: p.Version, FieldID: "other-tenant"},
		page.Answer{TenantID: "A", TaskID: p.TaskID, PageID: p.ID, Version: p.Version + 1, FieldID: "other-version"},
	})
	require.NoError(t, err)
	ctx, stats := mg.WithOpStats(ctxFor("A"))
	counts, err := s.CountPageAnswers(ctx, pages)
	require.NoError(t, err)
	require.Equal(t, want, counts)
	require.EqualValues(t, 1, stats.Ops())
}
