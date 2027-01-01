//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/utc"
)

// oldRows stores n answers of p, f0 to f<n-1>, as they were written before a
// row had a place, an hour ago.
func oldRows(t *testing.T, s *bench, p *page.Page, n int) {
	t.Helper()
	docs := make([]any, 0, n)
	at := utc.Now().Add(-time.Hour)
	for i := range n {
		docs = append(docs, bson.D{
			{Key: "_id", Value: bson.NewObjectIDFromTimestamp(at)}, {Key: "tenantID", Value: p.TenantID},
			{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}, {Key: "fieldID", Value: fmt.Sprintf("f%d", i)}, {Key: "value", Value: "v"},
		})
	}
	_, err := s.answerColl().InsertMany(context.Background(), docs)
	require.NoError(t, err)
}

// sortLast gives the row of a field an id that sorts after every id made now,
// as when the counter in the ids went back to zero after it.
func sortLast(t *testing.T, s *bench, p *page.Page, field string) {
	t.Helper()
	key := bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}, {Key: "fieldID", Value: field}}
	var row bson.M
	require.NoError(t, s.answerColl().FindOneAndDelete(context.Background(), key).Decode(&row))
	row["_id"] = bson.NewObjectIDFromTimestamp(utc.Now().Add(time.Hour))
	_, err := s.answerColl().InsertOne(context.Background(), row)
	require.NoError(t, err)
}

// stored returns the answers of a page version by field.
func stored(t *testing.T, s *bench, p *page.Page) map[string]string {
	t.Helper()
	list, err := s.Answers(ctxFor(p.TenantID), p)
	require.NoError(t, err)
	out := make(map[string]string, len(list))
	for _, a := range list {
		out[a.FieldID] = a.Value
	}
	require.Len(t, out, len(list), "one row for each field")
	return out
}

// Two saves of new fields look while one place is free. The first one is
// confirmed; the second gets a lower id and is refused all the same.
func TestSaveAnswer_TheLastPlaceIsTakenOnce(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	oldRows(t, s, p, page.MaxFields-1)
	ses := before(t, s, "insert", "pageAnswers", func() {
		require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "a", "confirmed"))
		sortLast(t, s, p, "a")
	})
	require.ErrorIs(t, s.on(ses).SaveAnswer(ctxFor("A"), p, "b", "late"), page.ErrTooMuch)
	got := stored(t, s, p)
	assert.Len(t, got, page.MaxFields)
	assert.Equal(t, "confirmed", got["a"])
	assert.NotContains(t, got, "b")
}

// A version at the cap whose field a sorts last by its id: a is edited, then
// the page is replaced. The new version has the edited answer.
func TestSaveAnswer_AnEditAtTheCapSurvivesAReplace(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	oldRows(t, s, p, page.MaxFields-1)
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "a", "first"))
	sortLast(t, s, p, "a")
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "a", "edited"))
	next, err := replaceWith(t, s, "A", p, "", `<input data-field="a">`)
	require.NoError(t, err)
	assert.Equal(t, "edited", stored(t, s, next)["a"])
	require.ErrorIs(t, s.SaveAnswer(ctxFor("A"), next, "b", "x"), page.ErrTooMuch, "the copies fill the new version")
}

// A version that got more rows than the cap before the places were kept: all of
// them were confirmed, so an edit and a replace keep them.
func TestSaveAnswer_AVersionOverTheCapKeepsItsRows(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	oldRows(t, s, p, page.MaxFields+1)
	last := fmt.Sprintf("f%d", page.MaxFields)
	sortLast(t, s, p, last)
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, last, "edited"))
	require.ErrorIs(t, s.SaveAnswer(ctxFor("A"), p, "new", "x"), page.ErrTooMuch)
	next, err := replaceWith(t, s, "A", p, "", `<input data-field="`+last+`">`)
	require.NoError(t, err)
	assert.Equal(t, "edited", stored(t, s, next)[last])
	n, err := s.answerColl().CountDocuments(context.Background(), bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: next.Version}})
	require.NoError(t, err)
	assert.EqualValues(t, page.MaxFields+1, n)
}

// Rows from before have no place. They count by their number.
func TestSaveAnswer_OldRowsCount(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	oldRows(t, s, p, page.MaxFields-2)
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "a", "x"))
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "b", "x"))
	require.ErrorIs(t, s.SaveAnswer(ctxFor("A"), p, "c", "x"), page.ErrTooMuch)
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "f0", "edited"))
	got := stored(t, s, p)
	assert.Len(t, got, page.MaxFields)
	assert.Equal(t, "edited", got["f0"])
}

// Twelve new fields at once and five free places: five are confirmed, and
// those are the ones that are stored.
func TestSaveAnswer_ManyAtOnceAtTheCap(t *testing.T) {
	t.Parallel()
	const free, saves = 5, 12
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	oldRows(t, s, p, page.MaxFields-free)
	errs := make([]error, saves)
	var wg sync.WaitGroup
	for i := range saves {
		wg.Go(func() { errs[i] = s.SaveAnswer(ctxFor("A"), p, fmt.Sprintf("new%d", i), "x") })
	}
	wg.Wait()
	got := stored(t, s, p)
	assert.Len(t, got, page.MaxFields)
	confirmed := 0
	for i, err := range errs {
		field := fmt.Sprintf("new%d", i)
		if err != nil {
			require.ErrorIs(t, err, page.ErrTooMuch)
			assert.NotContains(t, got, field)
			continue
		}
		confirmed++
		assert.Contains(t, got, field)
	}
	assert.Equal(t, free, confirmed)
}

// Two first saves of one field, the second one written between the look and
// the insert of the first: one row, and the save that wrote last stays.
func TestSaveAnswer_TheSameNewFieldTwice(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	ses := before(t, s, "insert", "pageAnswers", func() {
		require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "f", "other"))
	})
	require.NoError(t, s.on(ses).SaveAnswer(ctxFor("A"), p, "f", "mine"))
	assert.Equal(t, map[string]string{"f": "mine"}, stored(t, s, p))
}

// The insert is done and its answer never comes: the save fails, and the
// repeated one finds the row and takes no second place.
func TestSaveAnswer_TheAnswerOfTheInsertIsLost(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	oldRows(t, s, p, page.MaxFields-1)
	db := faulty(t, s)
	broken := s.on(db.Session())
	db.LoseAnswer("pageAnswers", 2) // the first write is the edit, which finds no row
	require.Error(t, broken.SaveAnswer(ctxFor("A"), p, "a", "first"))
	require.Equal(t, "first", stored(t, s, p)["a"], "the insert was done")
	require.NoError(t, broken.SaveAnswer(ctxFor("A"), p, "a", "again"))
	got := stored(t, s, p)
	assert.Len(t, got, page.MaxFields)
	assert.Equal(t, "again", got["a"])
}

// An edit of a carried answer makes it one of this version and keeps its place.
func TestSaveAnswer_AnEditOfACopyKeepsItsPlace(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "a", "first"))
	next, err := replaceWith(t, s, "A", p, "", `<p>no field</p>`)
	require.NoError(t, err)
	require.NoError(t, s.SaveAnswer(ctxFor("A"), next, "a", "edited"))
	list, err := s.Answers(ctxFor("A"), next)
	require.NoError(t, err)
	require.Len(t, list, 1, "the row is no longer marked as unseen")
	assert.Equal(t, "edited", list[0].Value)
	assert.Zero(t, list[0].From)
	assert.Equal(t, 1, list[0].Slot)
}

// One place is free and two saves of one new field overlap: the other one
// takes the place after this one looked for the row. This one is an edit then,
// and an edit is not refused at the cap.
func TestSaveAnswer_TheOtherSaveOfTheFieldTookTheLastPlace(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	oldRows(t, s, p, page.MaxFields-1)
	db := faulty(t, s)
	slow := s.on(db.Session())
	db.After("pageAnswers", 1, func() { assert.NoError(t, s.SaveAnswer(ctxFor("A"), p, "f", "a")) })
	require.NoError(t, slow.SaveAnswer(ctxFor("A"), p, "f", "ab"))
	got := stored(t, s, p)
	assert.Len(t, got, page.MaxFields)
	assert.Equal(t, "ab", got["f"])
}

// A hub from before the places, still running during a deploy, writes a whole
// row and takes its place away. The next new field finds a free place, and the
// cap holds.
func TestSaveAnswer_ARowThatLostItsPlace(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	oldRows(t, s, p, page.MaxFields-3)
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "a", "x"))
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "b", "x"))
	a := page.Answer{TenantID: "A", PageID: p.ID, Version: p.Version, FieldID: "b", Value: "old hub"}
	row := bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}, {Key: "fieldID", Value: "b"}}
	_, err := s.answerColl().ReplaceOne(context.Background(), row, a)
	require.NoError(t, err)
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "c", "x"))
	require.ErrorIs(t, s.SaveAnswer(ctxFor("A"), p, "d", "x"), page.ErrTooMuch)
	assert.Len(t, stored(t, s, p), page.MaxFields)
}
