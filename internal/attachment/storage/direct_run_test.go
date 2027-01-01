//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	entmocks "iamhero.dev/internal/entitlements/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// earlyUpload is a run's direct upload of review.md, prepared before any other
// file of that name and not checked yet.
type earlyUpload struct {
	jobs      *startedJobs
	task      bson.ObjectID
	token     string
	published int
	saved     func() // runs when the open page would refresh
}

func (e *earlyUpload) status(t *testing.T, s *attachment.Service) attachment.DirectStatus {
	out, err := s.DirectStatus(context.Background(), e.token, false)
	require.NoError(t, err)
	return out
}

func newEarlyUpload(t *testing.T) (*attachment.Service, context.Context, *earlyUpload) {
	store, objects := newDirectStore(t)
	mockJobs, jobs := newDirectJobs(t)
	e := &earlyUpload{jobs: jobs, task: bson.NewObjectID()}
	s := newSvc(t).WithBlobs(store).WithDirectUploads(mockJobs)
	s.WithRunPublisher(func(_ context.Context, _ attachment.RunUpload, _ bson.ObjectID, name string, _ []byte, save func(string) (string, error)) error {
		e.published++
		_, err := save(name)
		if e.saved != nil {
			e.saved()
		}
		return err
	})
	ctx := ctxFor(bson.NewObjectID().Hex())
	prep, err := s.PrepareRunUpload(ctx, e.task, attachment.RunUpload{}, "review.md", 50)
	require.NoError(t, err)
	objects.data[objects.key] = bytes.Repeat([]byte("a"), 50)
	time.Sleep(2 * time.Millisecond) // MongoDB keeps milliseconds
	e.token = strings.TrimSuffix(strings.TrimPrefix(prep.StatusURL, "/uploads/"), "/status")
	return s, ctx, e
}

// An upload that lost to a later one is still a success for its runner, also
// when the task and the plan are full, and leaves the later one alone.
func TestDirectRun_LosesToALaterFile(t *testing.T) {
	s, ctx, early := newEarlyUpload(t)
	jobs, task := early.jobs, early.task
	later, err := s.Replace(ctx, task, "review.md", []byte("later"))
	require.NoError(t, err)
	for i := 1; i < attachment.MaxPerTask; i++ {
		_, err = s.Add(ctx, task, "other.md", []byte("text"))
		require.NoError(t, err)
	}
	s.WithEntitlements(newCapPlan(t, s, 1))
	require.NoError(t, verifyDirect(t, s, jobs.in))
	require.Equal(t, attachment.DirectStatus{State: "ready"}, early.status(t, s))
	list, err := s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, attachment.MaxPerTask)
	_, err = s.Get(ctx, later.ID.Hex())
	require.NoError(t, err)
}

// The replaced file is gone by the time an open page hears of the new one.
func TestDirectRun_NoOldFileWhenPublished(t *testing.T) {
	s, ctx, early := newEarlyUpload(t)
	old := &attachment.Attachment{ID: bson.NewObjectID(), TenantID: tenant.MustGet(ctx), TaskID: early.task, Name: "review.md", Author: "bot", CreatedAt: utc.Now().Add(-time.Hour)}
	_, err := testSession(t).Collection("attachments").InsertOne(ctx, old)
	require.NoError(t, err)
	early.saved = func() {
		list, listErr := s.List(ctx, early.task)
		require.NoError(t, listErr)
		require.Len(t, list, 1)
		require.NotEqual(t, old.ID, list[0].ID)
	}
	require.NoError(t, verifyDirect(t, s, early.jobs.in))
	require.Equal(t, 1, early.published)
}

// A check that runs again after its file was replaced neither brings the file
// back nor publishes it on the run twice; one that stopped before its clean-up
// does the clean-up.
func TestDirectRun_ChecksAgain(t *testing.T) {
	s, ctx, early := newEarlyUpload(t)
	jobs, task := early.jobs, early.task
	require.NoError(t, verifyDirect(t, s, jobs.in))
	later, err := s.Add(ctx, task, "review.md", []byte("later")) // Add does not clean up
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, verifyDirect(t, s, jobs.in))
		list, listErr := s.List(ctx, task)
		require.NoError(t, listErr)
		require.Len(t, list, 1)
		require.Equal(t, later.ID, list[0].ID)
	}
	require.Equal(t, 1, early.published)
	require.Equal(t, attachment.DirectStatus{State: "ready"}, early.status(t, s))
}

// newCapPlan allows max bytes; used is what the tenant holds.
func newCapPlan(t *testing.T, s *attachment.Service, max int64) *entmocks.Checker {
	t.Helper()
	plan := entmocks.NewChecker(t)
	plan.EXPECT().CheckStorage(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, add int64) error {
		used, err := s.StorageUsed(ctx, []string{tenant.MustGet(ctx)})
		if err == nil && used+add > max {
			err = errx.Forbidden("over the plan")
		}
		return err
	}).Maybe()
	return plan
}

// The file being replaced does not count against the plan, on the direct
// path either; a run whose check stops half way loses nothing.
func TestDirectRun_ReplacesWithinThePlan(t *testing.T) {
	store, objects := newDirectStore(t)
	mockJobs, jobs := newDirectJobs(t)
	s := newSvc(t).WithBlobs(store).WithDirectUploads(mockJobs)
	s.WithEntitlements(newCapPlan(t, s, 100))
	s.WithRunPublisher(func(_ context.Context, _ attachment.RunUpload, _ bson.ObjectID, name string, _ []byte, save func(string) (string, error)) error {
		_, err := save(name)
		return err
	})
	// Its own tenant, new each time: the plan counts every file of the tenant,
	// and the other tests leave some behind.
	ctx, task := ctxFor(bson.NewObjectID().Hex()), bson.NewObjectID()
	_, err := s.Replace(ctx, task, "review.md", bytes.Repeat([]byte("a"), 80))
	require.NoError(t, err)

	upload := func(name string, size int) (attachment.DirectStatus, error) {
		prep, prepErr := s.PrepareRunUpload(ctx, task, attachment.RunUpload{}, name, size)
		require.NoError(t, prepErr)
		objects.data[objects.key] = bytes.Repeat([]byte("b"), size)
		verifyErr := verifyDirect(t, s, jobs.in)
		token := strings.TrimSuffix(strings.TrimPrefix(prep.StatusURL, "/uploads/"), "/status")
		out, statusErr := s.DirectStatus(context.Background(), token, false)
		require.NoError(t, statusErr)
		return out, verifyErr
	}
	objects.down = true
	out, err := upload("review.md", 90)
	require.Error(t, err, "the workflow tries again")
	require.Equal(t, "pending", out.State)
	list, err := s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, 80, list[0].Size)

	objects.down = false
	require.NoError(t, verifyDirect(t, s, jobs.in))
	list, err = s.List(ctx, task)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, 90, list[0].Size)

	out, err = upload("other.md", 20)
	require.NoError(t, err)
	require.Equal(t, "failed", out.State)
	require.Contains(t, out.Error, "over the plan")
}
