//go:build integration

package storage

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/mocks"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/service"
	"iamhero.dev/internal/wal"
	walmocks "iamhero.dev/internal/wal/mocks"
	walmodel "iamhero.dev/internal/wal/model"
	walsvc "iamhero.dev/internal/wal/service"
	walstorage "iamhero.dev/internal/wal/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// The report of a finished scan passes the WAL's own checks up to its limit and reads back
// sorted and in whole lines; one character more leaves the last repo to the project page.
func TestMongo_TheReportAtTheLimitOfAnEntry(t *testing.T) {
	const page = "https://iamhero.test/projects/DEMO"
	head := func(n int) string {
		return fmt.Sprintf("The scan with fixed rules was not complete.\n\n- repos: %d, not read in full: %d\n"+
			"- commits read: 5\n- findings: 3\n\nNot read in full:", n, n)
	}
	const tail = "\n\n[Project page](" + page + ")"
	// A line is "\n- acme/r0000: " and 85 runes: 100 in all.
	const count = 198
	spare := walmodel.MaxBody - count*100 - utf8.RuneCountInString(head(count)+tail)
	require.True(t, spare >= 0 && spare < 100, "spare %d", spare)

	ctx, s, id := open(t)
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	entries := walstorage.New(dockermongo.OwnDatabase(t))
	require.NoError(t, entries.EnsureIndexes(ctx))
	projects := walmocks.NewProjectChecker(t)
	projects.EXPECT().Check(mock.Anything, "DEMO").Return(nil)
	log, err := walsvc.New(walsvc.Config{Storage: entries, Projects: projects, Publisher: event.NewNoopPublisher(zap.NewNop()), Logger: zap.NewNop()})
	require.NoError(t, err)

	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for over := range 2 { // at the limit, then one character over
		var problems []model.Problem
		var lines []string
		for i := range count {
			p := model.Problem{Repo: fmt.Sprintf("acme/r%04d", i), Why: strings.Repeat("é", 85)}
			if i == 0 {
				p.Why += strings.Repeat("é", spare+over)
			}
			problems = append(problems, p)
			lines = append(lines, "\n- "+p.Repo+": "+p.Why)
		}
		slices.Reverse(problems)
		want := head(count) + strings.Join(lines, "") + tail
		require.Equal(t, walmodel.MaxBody+over, utf8.RuneCountInString(want))
		if over > 0 {
			want = head(count) + strings.Join(lines[:count-1], "") + "\n- and 1 more, see the project page" + tail
		}

		var appended *walmodel.Entry
		reports := mocks.NewReports(t)
		reports.EXPECT().Add(mock.Anything, id, mock.Anything).RunAndReturn(func(ctx context.Context, _ bson.ObjectID, r *secscan.Report) error {
			var err error
			appended, err = log.Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Title: r.Title, Body: r.Body, Author: "Security scan", Key: r.Key})
			return err
		}).Once()
		at := started.Add(time.Duration(over) * time.Hour) // a scan, and so a key, of its own
		scanner := &service.Scanner{Store: s, Reports: reports, Changed: func(context.Context, bson.ObjectID) {},
			Now: func() time.Time { return at }, PageURL: func(bson.ObjectID) string { return page }}

		require.NoError(t, scanner.Finish(ctx, id, &model.Result{StartedAt: at, Repos: count, Commits: 5, Found: 3, Problems: problems}))
		require.NotNil(t, appended)
		stored, err := entries.Get(ctx, "DEMO", appended.ID)
		require.NoError(t, err)
		assert.Equal(t, "Security scan: not complete, findings: 3", stored.Title, "over by %d", over)
		assert.Equal(t, want, stored.Body, "over by %d", over)
	}
}
