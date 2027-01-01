package mcpserver

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// Each page is a new read, and the database may give comments of the same millisecond in
// another order each time.
func TestGetTask_PagesThroughCommentsOfOneMoment(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	stored := make([]*taskmodel.Comment, 0, 6)
	for range 6 {
		stored = append(stored, &taskmodel.Comment{ID: bson.NewObjectID(), CreatedAt: at})
	}
	for _, limit := range []int{1, 2, 5} {
		in, got := GetTaskIn{Comments: true}, map[string]int{}
		for read := 0; len(got) < len(stored) && read < len(stored); read++ {
			fresh := slices.Clone(stored)
			if read%2 == 1 {
				slices.Reverse(fresh)
			}
			taskmodel.SortComments(fresh)
			asked, err := in.pick(fresh)
			require.NoError(t, err)
			for _, c := range newestComments(asked, limit) {
				got[c.ID]++
				in.CommentsBefore = c.ID
			}
		}
		require.Len(t, got, len(stored), "none is missed with %d a page", limit)
		for id, n := range got {
			require.Equal(t, 1, n, id)
		}
	}
}

func TestGetTask_PagesThroughComments(t *testing.T) {
	all := make([]*taskmodel.Comment, 0, 1+2*2*maxCommentsLimit)
	all = append(all, &taskmodel.Comment{ID: bson.NewObjectID(), Body: "the owner's word"}) // an old one does not say who
	for range 2 * maxCommentsLimit {
		all = append(all,
			&taskmodel.Comment{ID: bson.NewObjectID(), Body: "agent", AuthorType: string(actor.TypeAgent)},
			&taskmodel.Comment{ID: bson.NewObjectID(), Body: "person", AuthorType: string(actor.TypeUser)})
	}
	_, err := (&GetTaskIn{CommentsBy: commentsByPeople}).pick(all)
	require.Error(t, err, "it would be left out without a word")
	for by, want := range map[string]int{"": len(all), commentsByPeople: 2*maxCommentsLimit + 1} {
		in, got := GetTaskIn{Comments: true, CommentsBy: by}, []CommentView{}
		for {
			asked, err := in.pick(all)
			require.NoError(t, err)
			page := newestComments(asked, maxCommentsLimit)
			got = append(got, page...)
			if len(asked) == len(page) {
				break
			}
			in.CommentsBefore = page[len(page)-1].ID
		}
		require.Len(t, got, want, "each one once")
		require.Equal(t, "the owner's word", got[want-1].Body)
	}
}
