//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/utc"
)

// A browser loaded version 1, an agent replaced the page, then the browser's
// save arrives: it is refused, and neither version changes. Before, it was
// acknowledged on the archived version while the current one kept the old
// value.
func TestSaveAnswer_StalePageAfterReplaceIsRefused(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	tok, _, err := s.NewUploadLink(ctxFor(tid), bson.NewObjectID(), "DEMO-1", "Lines")
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "p.html", []byte(`<input data-field="line-01">`))
	require.NoError(t, err)
	require.NoError(t, s.SaveAnswer(ctxFor(tid), p, "line-01", "first"))

	got, err := replaceWith(t, s, tid, p, "", `<input data-field="line-01">`)
	require.NoError(t, err)

	err = s.SaveAnswer(ctxFor(tid), p, "line-01", "late") // p is the snapshot from before the replace
	require.ErrorIs(t, err, page.ErrPageReplaced)

	now, err := s.Answers(ctxFor(tid), got)
	require.NoError(t, err)
	require.Len(t, now, 1)
	assert.Equal(t, "first", now[0].Value, "the current version holds the carried answer")
	old, err := s.Answers(ctxFor(tid), p)
	require.NoError(t, err)
	require.Len(t, old, 1)
	assert.Equal(t, "first", old[0].Value, "the archive is not written either")
}

// The real Delete with a save racing it: an acknowledged save always ran
// before the delete removed the answers, so it leaves nothing behind. A
// refused one may leave a row of a page that no longer exists, which no
// read ever shows.
func TestDelete_RacingSaveLeavesNoAnswer(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	for range 5 {
		p := publish(t, s, bson.NewObjectID())
		done := make(chan error, 1)
		go func() { done <- s.SaveAnswer(ctxFor("A"), p, "f", "x") }()
		_, err := s.Delete(ctxFor("A"), p.ID.Hex())
		require.NoError(t, err)
		serr := <-done
		if serr != nil {
			require.ErrorIs(t, serr, page.ErrNotFound)
			continue
		}
		n, err := s.answerColl().CountDocuments(context.Background(), bson.D{{Key: "pageID", Value: p.ID}})
		require.NoError(t, err)
		assert.Zero(t, n)
	}
}

// A replace that runs between an answer's write and its second read of the
// page: the save is not acknowledged and nothing is rolled back, so an
// answer acknowledged earlier on the same field is not erased.
func TestSaveAnswer_ReplaceDuringSaveIsNotAcknowledged(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	tok, _, err := s.NewUploadLink(ctxFor(tid), bson.NewObjectID(), "DEMO-1", "Lines")
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "p.html", []byte(`<input data-field="f">`))
	require.NoError(t, err)
	require.NoError(t, s.SaveAnswer(ctxFor(tid), p, "f", "acknowledged"))

	var next *page.Page
	db := faulty(t, s)
	db.After("pageAnswers", 1, func() {
		var rerr error
		next, rerr = replaceWith(t, s, tid, p, "", `<input data-field="f">`)
		require.NoError(t, rerr)
	})
	require.ErrorIs(t, s.on(db.Session()).SaveAnswer(ctxFor(tid), p, "f", "late"), page.ErrPageReplaced)
	got, err := s.Answers(ctxFor(tid), next)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Contains(t, []string{"acknowledged", "late"}, got[0].Value, "the new version holds one of them; nothing was erased")
}

// A sealed page (a replace carrying answers) refuses saves until the seal
// is gone or stale.
func TestSaveAnswer_SealedPageIsRefused(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	db := faulty(t, s)
	db.After("pages", 1, func() { // the first write of the replace on the page is its seal
		require.ErrorIs(t, s.SaveAnswer(ctxFor("A"), p, "f", "x"), page.ErrPageReplaced)
		_, err := s.locks().DeleteMany(context.Background(), bson.D{})
		require.NoError(t, err)
		_, err = replaceWith(t, s, "A", p, "", "<p>second</p>")
		assert.ErrorIs(t, err, page.ErrReplaceRace, "a second replace cannot seal a sealed page")
		setSeal(t, s, p, bson.NewObjectID(), utc.Now()) // the seal is now another replace's
	})
	_, err := replaceWith(t, s.on(db.Session()), "A", p, "", "<p>first</p>")
	require.ErrorIs(t, err, page.ErrReplaceRace)
	require.ErrorIs(t, s.SaveAnswer(ctxFor("A"), p, "f", "x"), page.ErrPageReplaced, "another token does not unseal")

	_, err = s.coll().UpdateByID(context.Background(), p.ID,
		bson.D{{Key: "$unset", Value: bson.D{{Key: fieldSealedAt, Value: ""}, {Key: fieldSealToken, Value: ""}}}})
	require.NoError(t, err)
	refused := s.on(s.ses)
	refused.WithEntitlements(newQuota(t, refused, 0)) // the replace fails after its seal
	_, err = replaceWith(t, refused, "A", p, "", "<p>third</p>")
	require.ErrorContains(t, err, "plan")
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "f", "x"), "a failed replace takes its own seal off")
}

// A delete between the write and the second read: not acknowledged.
func TestSaveAnswer_DeleteDuringSaveIsNotAcknowledged(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	db := faulty(t, s)
	db.After("pageAnswers", 2, func() { // the edit that finds no row, then the insert
		_, derr := s.Delete(ctxFor("A"), p.ID.Hex())
		require.NoError(t, derr)
	})
	require.ErrorIs(t, s.on(db.Session()).SaveAnswer(ctxFor("A"), p, "f", "x"), page.ErrNotFound)
}

// A replace that switched the page after the delete read it: the delete's
// conditional removal misses, it reads the page again and removes the new
// record and the new bytes, so no object is left behind.
func TestDelete_AfterReplaceRemovesTheNewBytes(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	tok, _, err := s.NewUploadLink(ctxFor(tid), bson.NewObjectID(), "DEMO-1", "Lines")
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "p.html", []byte(`<p>one</p>`))
	require.NoError(t, err)
	var got *page.Page
	ses := before(t, s, "delete", "pages", func() { // the delete has read the record
		var rerr error
		got, rerr = replaceWith(t, s, tid, p, "", `<p>two</p>`)
		require.NoError(t, rerr)
	})

	gone, err := s.on(ses).Delete(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	require.NotEqual(t, p.StorageKey, got.StorageKey)
	assert.Equal(t, got.StorageKey, gone.StorageKey, "the record removed is the replaced one, so its bytes are the ones deleted")
	_, err = s.Get(ctxFor(tid), p.ID.Hex())
	require.ErrorIs(t, err, page.ErrNotFound)
	_, err = s.blobs.Get(context.Background(), got.StorageKey)
	require.ErrorIs(t, err, page.ErrNotFound)
}

// The delete runs completely between the save's first check and its write:
// the save answers 404 and its row does not stay behind.
func TestSaveAnswer_DeleteBeforeWriteLeavesNoRow(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	ses := before(t, s, "insert", "pageAnswers", func() {
		_, derr := s.Delete(ctxFor("A"), p.ID.Hex())
		require.NoError(t, derr)
	})
	require.ErrorIs(t, s.on(ses).SaveAnswer(ctxFor("A"), p, "f", "x"), page.ErrNotFound)
	n, err := s.answerColl().CountDocuments(context.Background(), bson.D{{Key: "pageID", Value: p.ID}})
	require.NoError(t, err)
	assert.Zero(t, n)
}

// A replace whose seal went stale resumes after another replace
// published: it was given its own version number, so its copies and its
// clean-up never touch the published version's answers, and it cannot
// switch the page.
func TestReplace_StaleReplaceResumingKeepsPublishedAnswers(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	tok, _, err := s.NewUploadLink(ctxFor(tid), bson.NewObjectID(), "DEMO-1", "Lines")
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "p.html", []byte(`<input data-field="f">`))
	require.NoError(t, err)
	require.NoError(t, s.SaveAnswer(ctxFor(tid), p, "f", "x"))

	var lost int
	var won *page.Page
	db := faulty(t, s)
	db.After("pages", 1, func() { // the loser has sealed; it sleeps past its seal and its lock
		var sealed struct {
			Seq int `bson:"versionSeq"`
		}
		require.NoError(t, s.coll().FindOne(context.Background(), bson.D{{Key: "_id", Value: p.ID}}).Decode(&sealed))
		lost = sealed.Seq
		_, uerr := s.coll().UpdateByID(context.Background(), p.ID,
			bson.D{{Key: "$set", Value: bson.D{{Key: fieldSealedAt, Value: utc.Now().Add(-2 * staleSeal)}}}})
		require.NoError(t, uerr)
		expireLock(t, s, tid)
		var werr error
		won, werr = replaceWith(t, s, tid, p, "", `<input data-field="f">`) // the winner publishes
		require.NoError(t, werr)
	})
	// The loser wakes up: copies, fails to switch, cleans up.
	_, err = replaceWith(t, s.on(db.Session()), tid, p, "", `<input data-field="f">`)
	require.ErrorIs(t, err, page.ErrReplaceRace)
	require.NotEqual(t, lost, won.Version, "each replace has its own number")

	got, err := s.Answers(ctxFor(tid), won)
	require.NoError(t, err)
	require.Len(t, got, 1, "the published page keeps its answer")
	assert.Equal(t, "x", got[0].Value)
}

// A replace whose seal went stale: the next save breaks the seal before it
// is acknowledged, so that replace can no longer publish a version that
// lacks the acknowledged answer.
func TestSaveAnswer_BreaksStaleSealSoOldReplaceCannotPublish(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	stale := bson.NewObjectID()
	setSeal(t, s, p, stale, utc.Now().Add(-2*staleSeal))

	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "f", "acknowledged"))
	// The old replace's switch matches on its token: it no longer can.
	n, err := s.coll().CountDocuments(context.Background(), bson.D{{Key: "_id", Value: p.ID}, {Key: fieldSealToken, Value: stale}})
	require.NoError(t, err)
	assert.Zero(t, n, "the stale seal is gone")
}
