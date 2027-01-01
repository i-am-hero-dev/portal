//go:build integration

package storage

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/utc"
)

const batch = 20

// queue adds the findings of lines from to to, each found a second after the one before,
// and stores them in the opposite order.
func queue(ctx context.Context, t *testing.T, s *Mongo, project bson.ObjectID, from, to int, start time.Time) {
	t.Helper()
	var all []model.Finding
	for line := to; line >= from; line-- {
		all = append(all, finding(project, line, start.Add(time.Duration(line)*time.Second)))
	}
	require.NoError(t, s.AddFindings(ctx, all))
}

func take(ctx context.Context, t *testing.T, s *Mongo) (byLine map[int]bson.ObjectID, lines []int) {
	t.Helper()
	got, err := s.Waiting(ctx, batch)
	require.NoError(t, err)
	byLine = map[int]bson.ObjectID{}
	for i := range got {
		byLine[got[i].Line] = got[i].ID
		lines = append(lines, got[i].Line)
	}
	require.Len(t, byLine, len(got), "none is taken twice")
	return byLine, lines
}

func span(from, to int) (out []int) {
	for line := from; line <= to; line++ {
		out = append(out, line)
	}
	return out
}

func TestMongo_AFailedFindingIsTakenFromAFullQueue(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	queue(ctx, t, s, project, 1, 1, at)
	ids, _ := take(ctx, t, s)
	require.NoError(t, s.Tried(ctx, ids[1], at))
	queue(ctx, t, s, project, 2, 31, at)

	_, lines := take(ctx, t, s)
	require.Equal(t, append(span(2, 20), 1), lines, "the 19 oldest new ones and the failed one")
}

func TestMongo_FindingsThatKeepFailingTakeTurns(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	queue(ctx, t, s, project, 1, 2, at)
	ids, _ := take(ctx, t, s)
	require.NoError(t, s.Tried(ctx, ids[1], at.Add(time.Second)))
	require.NoError(t, s.Tried(ctx, ids[2], at))

	var tried []int
	for sweep := range 3 {
		queue(ctx, t, s, project, 100*(sweep+1), 100*(sweep+1)+batch, at)
		got, _ := take(ctx, t, s)
		require.Len(t, got, batch)
		for line, id := range got {
			if line > 2 {
				require.NoError(t, s.Linked(ctx, id, "DEMO-7"))
				continue
			}
			tried = append(tried, line)
			require.NoError(t, s.Tried(ctx, id, at.Add(time.Duration(sweep+1)*time.Minute)))
		}
	}
	require.Equal(t, []int{2, 1, 2}, tried)
}

func TestMongo_SparePlacesAreFilled(t *testing.T) {
	ctx, s, project := open(t)
	at := utc.Now().Truncate(time.Millisecond)
	queue(ctx, t, s, project, 1, 25, at)
	ids, lines := take(ctx, t, s)
	require.Equal(t, span(1, 20), lines, "only new ones wait")

	for line := 1; line <= 20; line++ {
		require.NoError(t, s.Tried(ctx, ids[line], at.Add(time.Duration(line)*time.Second)))
	}
	ids, lines = take(ctx, t, s)
	require.Equal(t, append(span(21, 25), span(1, 15)...), lines, "five new ones leave 15 places")

	for line := 21; line <= 25; line++ {
		require.NoError(t, s.Tried(ctx, ids[line], at.Add(time.Duration(line)*time.Second)))
	}
	_, lines = take(ctx, t, s)
	require.Equal(t, span(1, 20), lines, "only failed ones wait")
}
