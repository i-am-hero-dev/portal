package service_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// memUploads is the upload storage in memory, keyed by session and version.
type memUploads struct {
	docs map[string]*model.TranscriptUpload
}

func upKey(sid string, v bson.ObjectID) string { return sid + "/" + v.Hex() }

func (m *memUploads) PutUpload(_ context.Context, u *model.TranscriptUpload) error {
	u.Version = bson.NewObjectID()
	cp := *u
	m.docs[upKey(u.SessionID, u.Version)] = &cp
	return nil
}

func (m *memUploads) FindUpload(_ context.Context, sid string, v bson.ObjectID) (*model.TranscriptUpload, error) {
	u, ok := m.docs[upKey(sid, v)]
	if !ok {
		return nil, agentevent.ErrUploadNotFound
	}
	return u, nil
}

func (m *memUploads) DeleteUpload(_ context.Context, sid string, v bson.ObjectID) error {
	delete(m.docs, upKey(sid, v))
	return nil
}

// recordJobs records the jobs it was asked to start.
type recordJobs struct {
	started []agentevent.TranscriptJob
	err     error
}

func (j *recordJobs) Start(_ context.Context, job agentevent.TranscriptJob) error {
	if j.err != nil {
		return j.err
	}
	j.started = append(j.started, job)
	return nil
}

// asyncRig is a transcript service whose cleaning runs in a job, plus the
// Cleaner the waiter would run.
type asyncRig struct {
	*rig
	svc     *service.TranscriptService
	cleaner *service.Cleaner
	uploads *memUploads
	jobs    *recordJobs
}

func newAsyncRig(t *testing.T) *asyncRig {
	t.Helper()
	r := newRig(t)
	a := &asyncRig{rig: r, uploads: &memUploads{docs: map[string]*model.TranscriptUpload{}}, jobs: &recordJobs{}}
	var err error
	a.svc, err = service.NewTranscriptService(service.TranscriptConfig{
		Transcripts: r.store, Intervals: r.ivs, Tasks: areaTasks{}, Uploads: a.uploads, Jobs: a.jobs,
		Logger: zap.NewNop(), Clock: r.clk.Now,
	})
	require.NoError(t, err)
	a.cleaner = service.NewCleaner(r.store, r.ivs, a.uploads, zap.NewNop(), r.clk.Now)
	return a
}

// accept sends a gzip body, as the hook does.
func (a *asyncRig) accept(t *testing.T, turns ...model.TurnInput) (*agentevent.TranscriptResult, error) {
	t.Helper()
	in := &model.TranscriptInput{SessionID: "s1", Turns: turns}
	raw, err := json.Marshal(in)
	require.NoError(t, err)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err = zw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return a.svc.Accept(a.ctx, buf.Bytes(), true, "mac")
}

const leakedToken = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"

func TestTranscript_Accept_StoresTheUploadAndNothingReadable(t *testing.T) {
	a := newAsyncRig(t)
	res, err := a.accept(t, user(1, "my token is "+leakedToken))
	require.NoError(t, err)
	assert.Zero(t, res.Turns, "how many turns are stored is not known before the job ran")

	require.Len(t, a.jobs.started, 1)
	assert.Equal(t, "u1", a.jobs.started[0].TenantID)
	assert.Contains(t, a.uploads.docs, upKey("s1", a.jobs.started[0].Version))
	// Until the job has run no reader can see a turn, raw or cleaned.
	_, err = a.store.FindTranscript(a.ctx, "s1")
	assert.ErrorIs(t, err, agentevent.ErrTranscriptNotFound)
}

// The job runs without a request, so it has to say whose session it cleans.
func TestTranscript_Accept_TheJobNamesTheOwner(t *testing.T) {
	a := newAsyncRig(t)
	a.ctx = actor.WithOwner(a.ctx, "alice")
	_, err := a.accept(t, user(1, "hello"))
	require.NoError(t, err)
	require.Len(t, a.jobs.started, 1)
	assert.Equal(t, "alice", a.jobs.started[0].OwnerID)
}

func TestTranscript_Process_ShowsOnlyRedactedTurnsAndRemovesTheUpload(t *testing.T) {
	a := newAsyncRig(t)
	_, err := a.accept(t, user(1, "my token is "+leakedToken))
	require.NoError(t, err)

	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[0].Version))

	turns, err := a.store.TurnsRange(a.ctx, "s1", 0, 10)
	require.NoError(t, err)
	require.Len(t, turns, 1)
	assert.NotContains(t, turns[0].Text, leakedToken)
	assert.Contains(t, turns[0].Text, model.Redacted)
	assert.Empty(t, a.uploads.docs, "a cleaned upload is removed")
	// Running the job again changes nothing.
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[0].Version))
}

func TestTranscript_Process_EveryUploadHasItsOwnJobAndTheNewestResultStays(t *testing.T) {
	a := newAsyncRig(t)
	_, err := a.accept(t, user(1, "first"))
	require.NoError(t, err)
	_, err = a.accept(t, user(1, "first"), user(2, "second"))
	require.NoError(t, err)
	require.Len(t, a.jobs.started, 2)

	// The newer upload is cleaned first, the older one after it: the older
	// payload must not replace the newer.
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[1].Version))
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[0].Version))
	turns, err := a.store.TurnsRange(a.ctx, "s1", 0, 10)
	require.NoError(t, err)
	assert.Len(t, turns, 2)
	assert.Empty(t, a.uploads.docs)
}

func TestTranscript_Accept_RefusesWhatCleaningWouldRefuse(t *testing.T) {
	a := newAsyncRig(t)
	_, err := a.accept(t, model.TurnInput{At: ti(1), Role: "system", Text: "x"})
	require.Error(t, err)
	assert.True(t, errx.IsDomainError(err))
	assert.Empty(t, a.uploads.docs, "a refused body is not stored")
	assert.Empty(t, a.jobs.started)
}

func TestTranscript_Accept_FailedStartFailsTheRequestAndKeepsTheUpload(t *testing.T) {
	a := newAsyncRig(t)
	a.jobs.err = errors.New("temporal is away")
	_, err := a.accept(t, user(1, "hello"))
	require.Error(t, err)
	assert.Len(t, a.uploads.docs, 1, "the upload stays; nothing is lost")
}

func TestTranscript_Process_DropsAnUploadThatCannotBeCleaned(t *testing.T) {
	a := newAsyncRig(t)
	up := &model.TranscriptUpload{SessionID: "s1", Body: []byte("not json")}
	require.NoError(t, a.uploads.PutUpload(a.ctx, up))
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", up.Version))
	assert.Empty(t, a.uploads.docs, "retrying a bad body would fail the same way")
}

func TestTranscript_Accept_WithoutAJobRunnerCleansInTheRequest(t *testing.T) {
	r := newRig(t)
	raw, err := json.Marshal(&model.TranscriptInput{SessionID: "s1", Turns: []model.TurnInput{user(1, "token "+leakedToken)}})
	require.NoError(t, err)
	res, err := r.tr.Accept(r.ctx, raw, false, "mac")
	require.NoError(t, err)
	assert.Equal(t, 1, res.Turns)
	turns, err := r.store.TurnsRange(r.ctx, "s1", 0, 10)
	require.NoError(t, err)
	assert.NotContains(t, turns[0].Text, leakedToken)
}

// The request reads only the head of the body; a body that is broken further
// on is accepted and then dropped by the job, which logs it.
func TestTranscript_Accept_ABodyBrokenAfterItsHeadIsDroppedByTheJob(t *testing.T) {
	a := newAsyncRig(t)
	body := []byte(`{"session_id":"s1","turns":[{"at":"` + ti(1) + `","role":"user","text":"hi"}, this is not json`)
	_, err := a.svc.Accept(a.ctx, body, false, "mac")
	require.NoError(t, err)
	require.Len(t, a.jobs.started, 1)

	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[0].Version))
	_, err = a.store.FindTranscript(a.ctx, "s1")
	assert.ErrorIs(t, err, agentevent.ErrTranscriptNotFound)
	assert.Empty(t, a.uploads.docs, "retrying a broken body would fail the same way")
}

// A later upload with a good head and a broken tail must not take the earlier,
// valid upload with it, whichever job runs first.
func TestTranscript_Process_ABrokenNewerUploadKeepsTheValidOlderOne(t *testing.T) {
	for _, brokenFirst := range []bool{false, true} {
		a := newAsyncRig(t)
		_, err := a.accept(t, user(1, "good"))
		require.NoError(t, err)
		bad := []byte(`{"session_id":"s1","turns":[{"at":"` + ti(2) + `","role":"user","text":"hi"}, nope`)
		_, err = a.svc.Accept(a.ctx, bad, false, "mac")
		require.NoError(t, err)
		require.Len(t, a.jobs.started, 2)

		order := []int{0, 1}
		if brokenFirst {
			order = []int{1, 0}
		}
		for _, i := range order {
			require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[i].Version))
		}
		turns, err := a.store.TurnsRange(a.ctx, "s1", 0, 10)
		require.NoError(t, err)
		require.Len(t, turns, 1, "brokenFirst=%v", brokenFirst)
		assert.Equal(t, "good", turns[0].Text)
	}
}

// The head check takes the first session_id; the whole body may name another
// one later. Nothing is written under either.
func TestTranscript_Process_DropsABodyWhoseSessionIDChangesLater(t *testing.T) {
	a := newAsyncRig(t)
	body := []byte(`{"session_id":"s1","turns":[{"at":"` + ti(1) + `","role":"user","text":"hi"}],"session_id":"s2"}`)
	_, err := a.svc.Accept(a.ctx, body, false, "mac")
	require.NoError(t, err)
	require.NoError(t, a.cleaner.Process(a.ctx, "s1", a.jobs.started[0].Version))
	for _, sid := range []string{"s1", "s2"} {
		_, err = a.store.FindTranscript(a.ctx, sid)
		assert.ErrorIs(t, err, agentevent.ErrTranscriptNotFound, sid)
	}
	assert.Empty(t, a.uploads.docs)
}
