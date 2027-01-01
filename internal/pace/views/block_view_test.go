package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/pace/model"
)

func cells(b Block, id string) (Cell, Cell) {
	for _, l := range b.Rows {
		if l.ID == id {
			return l.This, l.Last
		}
	}
	return Cell{}, Cell{}
}

func TestNewBlock(t *testing.T) {
	median := 30.0
	row := &model.Row{
		This:   model.Week{Done: 10, Repairs: 6, Enough: true, Rollbacks: 1, Reopened: 2, Timed: 5, MedianHours: &median, NotLive: 3},
		Before: model.Week{Done: 4, Repairs: 4, Rollbacks: 1, Timed: 2, MedianHours: &median},
	}
	b := NewBlock("p1", row, 50, 2)
	this, last := cells(b, "repairs")
	assert.Equal(t, Cell{Text: "6 · 60\u00a0%", Over: true, Limit: "over 50 %"}, this, "60 % is over 50 %")
	assert.Equal(t, Cell{Text: "4 · " + TooFew, Dim: true}, last, "4 done tasks are too few: nothing is marked")
	this, last = cells(b, "back")
	assert.True(t, this.Over, "3 taken back is over 2")
	assert.False(t, last.Over)
	b2 := NewBlock("p1", &model.Row{Before: model.Week{Done: 2, Rollbacks: 3}}, 50, 2)
	_, last = cells(b2, "back")
	assert.True(t, last.Over, "taken back is marked also in a week of too few tasks")
	this, last = cells(b, "live")
	assert.Equal(t, "30.0 h", this.Text)
	assert.Equal(t, TooFew, last.Text, "2 known times are too few")
	this, _ = cells(b, "notlive")
	assert.Equal(t, "3", this.Text)

	b = NewBlock("p1", row, 60, 3)
	this, _ = cells(b, "repairs")
	assert.False(t, this.Over, "exactly at the limit is not over it")
	this, _ = cells(b, "back")
	assert.False(t, this.Over)
}

func TestNewBlock_APartOfAPercent(t *testing.T) {
	b := NewBlock("p1", &model.Row{
		This:   model.Week{Done: 51, Repairs: 26, Enough: true},
		Before: model.Week{Done: 6, Repairs: 3, Enough: true},
	}, 50, 2)
	this, last := cells(b, "repairs")
	assert.Equal(t, Cell{Text: "26 · 51\u00a0%", Over: true, Limit: "over 50 %"}, this)
	assert.Equal(t, Cell{Text: "3 · 50\u00a0%", Limit: "over 50 %"}, last, "exactly at the limit")

	b = NewBlock("p1", &model.Row{Before: model.Week{Done: 6, Repairs: 1, Enough: true}}, 16, 2)
	_, last = cells(b, "repairs")
	assert.Equal(t, Cell{Text: "1 · 16.7\u00a0%", Over: true, Limit: "over 16 %"}, last, "the week before too")
}

func TestPaceBlock_Help(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, PaceBlock(NewBlock("p1", nil, 50, 2)).Render(context.Background(), &buf))
	for _, said := range []string{
		"7 days back from the moment of the count", "tasks cancelled without being done", "deleted tasks", "a parent task that closed by itself", "parent task that opened by itself because of its subtasks is not counted",
		"each rollback counts once, in the week when it was first reported", "without an id is not counted", "no release to production on record",
		"a task counts once, in the week when it was last opened again", "commit subjects", "revert commits",
		"Now: repairs 50 %, taken back 2.",
	} {
		assert.Contains(t, buf.String(), said)
	}
}

func TestPaceBlock_NotCountedYet(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, PaceBlock(NewBlock("p1", nil, 50, 2)).Render(context.Background(), &buf))
	assert.Contains(t, buf.String(), "not counted yet")
	assert.Contains(t, buf.String(), `href="/projects/p1/settings/pace"`)
	assert.NotContains(t, buf.String(), "<table")
}

func TestHours(t *testing.T) {
	assert.Equal(t, "30 min", hours(0.5))
	assert.Equal(t, "47.5 h", hours(47.5))
	assert.Equal(t, "2.0 d", hours(48))
}
