package notice_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/assignnotify"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/notice"
	"iamhero.dev/internal/thought"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/tenant"
)

type owner struct {
	notes            []*thought.CreateInput
	pushes           []assignnotify.Notice
	noteErr, pushErr error
}

func (o *owner) Create(_ context.Context, in *thought.CreateInput) (*thoughtmodel.Thought, error) {
	if o.noteErr != nil {
		return nil, o.noteErr
	}
	o.notes = append(o.notes, in)
	return &thoughtmodel.Thought{}, nil
}

func (o *owner) Start(_ context.Context, n assignnotify.Notice) error {
	o.pushes = append(o.pushes, n)
	return o.pushErr
}

func TestBudgets_NoteAndPush(t *testing.T) {
	set := &model.Settings{ProjectID: bson.NewObjectID(), Goal: "DEMO-1", OwnerID: "alice"}
	link := "\nRaise the limit:\nhttps://hub.example/projects/" + set.ProjectID.Hex() + "/settings/orchestrator"
	budget := func(reviews bool, spent, limit float64) orchestrator.Budget {
		return orchestrator.Budget{Reviews: reviews, LimitUSD: limit, Spent: model.Spent{USD: spent}}
	}
	const split = " USD spent. Today: orchestrator and its runs 16.60 USD, reviews 7.90 USD.\n"
	for name, c := range map[string]struct {
		n          orchestrator.BudgetNotice
		head, note string
	}{
		"near": {
			orchestrator.BudgetNotice{Budget: budget(false, 24.5, 30), PerHour: 3, RunsOut: time.Date(2026, 5, 1, 14, 20, 0, 0, time.UTC)},
			"DEMO: 81% of the day budget of the orchestrator is used", "24.50 of 30.00" + split + "At the present rate (3.00 USD an hour) it is used up at about 14:20 UTC.",
		},
		"near, written after the stop": {
			orchestrator.BudgetNotice{Budget: budget(false, 24.5, 30), PerHour: 3, RunsOut: time.Date(2026, 5, 1, 14, 20, 0, 0, time.UTC), At: time.Date(2026, 5, 1, 12, 5, 0, 0, time.UTC), Late: orchestrator.LateStopped},
			"DEMO: 81% of the day budget of the orchestrator is used", "This warning is from 12:05 UTC and was not confirmed then. The limit is reached meanwhile.\n24.50 of 30.00 USD spent. Until then: orchestrator and its runs 16.60 USD, reviews 7.90 USD.\nThe forecast of 12:05 UTC: used up at about 14:20 UTC, at 3.00 USD an hour.",
		},
		"near, written hours later": {
			orchestrator.BudgetNotice{Budget: budget(false, 24.5, 30), PerHour: 3, RunsOut: time.Date(2026, 5, 1, 14, 20, 0, 0, time.UTC), At: time.Date(2026, 5, 1, 12, 5, 0, 0, time.UTC), Late: orchestrator.LateHours},
			"DEMO: 81% of the day budget of the orchestrator is used", "This warning is from 12:05 UTC and was not confirmed then.\n24.50 of 30.00 USD spent. Until then: orchestrator and its runs 16.60 USD, reviews 7.90 USD.\nThe forecast of 12:05 UTC: used up at about 14:20 UTC, at 3.00 USD an hour.",
		},
		"near, but it lasted, written after the stop": {
			orchestrator.BudgetNotice{Budget: budget(false, 24.5, 30), PerHour: 0.1, At: time.Date(2026, 5, 1, 12, 5, 0, 0, time.UTC), Late: orchestrator.LateStopped},
			"DEMO: 81% of the day budget of the orchestrator is used", "This warning is from 12:05 UTC and was not confirmed then. The limit is reached meanwhile.\n24.50 of 30.00 USD spent. Until then: orchestrator and its runs 16.60 USD, reviews 7.90 USD.\nThe forecast of 12:05 UTC: it lasts for the day, at 0.10 USD an hour.",
		},
		"stopped, written on the next day": {
			orchestrator.BudgetNotice{Budget: budget(true, 20.1, 20), At: time.Date(2026, 5, 1, 23, 59, 55, 0, time.UTC), Late: orchestrator.LateDay},
			"DEMO: the day budget of the reviews was used up on 1 May (UTC)", "This is about 1 May (UTC) and was not confirmed on that day. The budget of today is a new one.\n20.10 of 20.00 USD spent. On 1 May (UTC): orchestrator and its runs 16.60 USD, reviews 7.90 USD.",
		},
		"near, but it lasts": {
			orchestrator.BudgetNotice{Budget: budget(true, 16, 20), PerHour: 0.1},
			"DEMO: 80% of the day budget of the reviews is used", "16.00 of 20.00" + split + "At the present rate (0.10 USD an hour) it lasts until 00:00 UTC.",
		},
		"stopped": {
			orchestrator.BudgetNotice{Budget: budget(false, 30.5, 30)},
			"DEMO: orchestrator stopped, the day budget is used up", "30.50 of 30.00" + split + "No new run starts until 00:00 UTC, live ones finish. Reviews still start.",
		},
		"both stopped": {
			orchestrator.BudgetNotice{Budget: budget(false, 30.5, 30), OtherUsed: true},
			"DEMO: orchestrator stopped, the day budget is used up", "30.50 of 30.00" + split + "No new run starts until 00:00 UTC, live ones finish. Hosted reviews are stopped too.",
		},
		"the reviews as well": {
			orchestrator.BudgetNotice{Budget: budget(true, 20.5, 20), OtherUsed: true},
			"DEMO: reviews stopped, the day budget is used up", "20.50 of 20.00" + split + "No hosted review starts until 00:00 UTC, live ones finish. The orchestrator is stopped too.",
		},
		"reviews stopped": {
			orchestrator.BudgetNotice{Budget: budget(true, 20.5, 20)},
			"DEMO: reviews stopped, the day budget is used up", "20.50 of 20.00" + split + "No hosted review starts until 00:00 UTC, live ones finish. The orchestrator goes on.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := &owner{}
			c.n.WorkUSD, c.n.ReviewsUSD = 16.6, 7.9
			b := &notice.Budgets{Inbox: o, Push: o, BaseURL: "https://hub.example", Log: zap.NewNop()}
			ctx := tenant.Set(t.Context(), "acme")
			require.NoError(t, b.Budget(ctx, set, &c.n))
			require.Len(t, o.notes, 1)
			assert.Equal(t, c.head+"\n"+c.note+link, o.notes[0].Content)
			assert.Contains(t, o.notes[0].Tags, thoughtmodel.TagNotice, "no agent sees it")
			if c.n.Late == orchestrator.LateDay || c.n.Late == orchestrator.LateStopped {
				assert.Empty(t, o.pushes, "it would replace the push of the stop")
				return
			}
			require.Len(t, o.pushes, 1)
			o.noteErr = thought.ErrThoughtExists
			require.NoError(t, b.Budget(ctx, set, &c.n), "an earlier try wrote it")
			assert.Len(t, o.pushes, 1)
			o.noteErr = nil
			p := assignnotify.PayloadFor(o.pushes[0])
			assert.Equal(t, c.head, p.Title)
			assert.Equal(t, "/projects/"+set.ProjectID.Hex()+"/settings/orchestrator", p.URL)
			assert.NotContains(t, p.Body, "…", "the whole line fits")
			assert.Equal(t, "alice", o.pushes[0].AssigneeID)

			o.pushErr = errors.New("no temporal")
			require.NoError(t, b.Budget(ctx, set, &c.n), "the note is there")
			o.noteErr = errors.New("no database")
			require.Error(t, b.Budget(ctx, set, &c.n))
			assert.Len(t, o.pushes, 2, "no push without the note: the next look sends both")
		})
	}
}
