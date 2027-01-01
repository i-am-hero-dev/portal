package handlers_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli"
	taskmodel "iamhero.dev/internal/task/model"
)

type directRig struct {
	client *runnercli.Client
	old    *runnercli.Client // never told of direct uploads
	desk   *uploadDesk
	task   *taskmodel.Task
	lease  func() (*model.Run, context.Context)
	run    func(id bson.ObjectID) *model.Run
}

// newDirectRig is the real runner client against the real hub routes.
func newDirectRig(t *testing.T) *directRig {
	t.Helper()
	ctx := context.Background()
	e, tasks, desk := directEnv(t)
	d := &directRig{desk: desk, task: tasks.add("DEMO-1")}
	token := e.pairAs(t, "alice")
	d.client, d.old = runnercli.NewClient(hubURL, token), runnercli.NewClient(hubURL, token)
	d.client.SetUploadPoll(10 * time.Millisecond)
	hello, err := d.client.Hello(ctx, &proto.Hello{})
	require.NoError(t, err)
	require.True(t, hello.DirectUploads)
	d.run = func(id bson.ObjectID) *model.Run {
		r, getErr := lastRuns.Get(ctx, "alice", id)
		require.NoError(t, getErr)
		return r
	}
	d.lease = func() (*model.Run, context.Context) {
		queueAuto(t, d.task)
		got, leaseErr := d.client.Lease(ctx, false)
		require.NoError(t, leaseErr)
		require.NotNil(t, got)
		id, idErr := bson.ObjectIDFromHex(got.ID)
		require.NoError(t, idErr)
		return d.run(id), proto.WithLeaseEpoch(ctx, got.LeaseEpoch)
	}
	return d
}

// finish ends a run, so the task can have the next one.
func (d *directRig) finish(t *testing.T, ctx context.Context, r *model.Run) {
	t.Helper()
	for _, state := range []string{model.RunExited, model.RunCleaned} {
		_, err := d.client.Report(ctx, r.ID.Hex(), &proto.Report{State: state})
		require.NoError(t, err)
	}
}

const testPNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\x00\x00\x00\x00\x00"

// The hub hands out the address and never gets the bytes; the check of the upload
// lists the file on the run and tells the open pages.
func TestDirectClient_FilesGoPastTheHub(t *testing.T) {
	d := newDirectRig(t)
	att := newAttachLog(t, anyFile)
	lastService.SetAttacher(att.store)
	r, ctx := d.lease()
	require.NoError(t, d.client.AttachShot(ctx, r.ID.Hex(), "today-390-dark.png", []byte(testPNG)))
	require.NoError(t, d.client.AttachFile(ctx, r.ID.Hex(), "review.md", []byte("# fine")))
	got := d.run(r.ID)
	require.Equal(t, []string{"browser-today-390-dark.png"}, got.Shots)
	require.Equal(t, []string{"review.md"}, got.Files)
	grant := attachment.RunUpload{LeaseEpoch: r.LeaseEpoch, RunID: r.ID, RunnerID: *r.RunnerID}
	shot := grant
	shot.Shot = true
	require.Equal(t, []upload{{"alice", d.task.ID, shot, "today-390-dark.png", len(testPNG)}, {"alice", d.task.ID, grant, "review.md", len("# fine")}}, d.desk.uploads)
	require.Equal(t, []byte("# fine"), d.desk.store.objs["1"])
	require.Empty(t, att.got, "no bytes came to the hub")
	require.Equal(t, 2, d.desk.pushes)
}

// A refused result file is named on the run with its reason, whether the hub
// refuses it before the upload or the waiter after it.
func TestDirectClient_RefusalsAreRecordedOnTheRun(t *testing.T) {
	d := newDirectRig(t)
	r, ctx := d.lease()
	id := r.ID.Hex()
	d.desk.refuse["tool.exe"] = attachment.ErrType // the check of the content
	require.Error(t, d.client.AttachFile(ctx, id, "tool.exe", []byte("MZ\x00\x01")))
	require.Error(t, d.client.AttachFile(ctx, id, "empty.txt", nil))
	require.Error(t, d.client.AttachFile(ctx, id, "big.txt", make([]byte, attachment.MaxSize+1)))
	require.Error(t, d.client.AttachFile(ctx, id, strings.Repeat("n", 201)+".txt", []byte("x")))
	full := make([]string, 0, proto.MaxRunFiles)
	for i := range proto.MaxRunFiles {
		full = append(full, "f"+strconv.Itoa(i)+".txt")
	}
	require.NoError(t, lastRuns.Set(ctx, "alice", r.ID, bson.D{{Key: "files", Value: full}}))
	require.Error(t, d.client.AttachFile(ctx, id, "late.txt", []byte("x")))
	require.Error(t, d.client.AttachShot(ctx, id, "evil.png", []byte(testPNG)))

	got := d.run(r.ID)
	require.Equal(t, []string{
		"tool.exe: " + attachment.ErrType.Error(),
		"empty.txt: " + attachment.ErrType.Error(),
		"big.txt: " + attachment.ErrTooBig.Error(),
		"(no name): a file needs a name of at most 200 bytes",
		"late.txt: more than 10 files",
	}, got.FilesSkipped)
	require.Equal(t, full, got.Files, "a refused file takes no place")
	require.Equal(t, 2, d.desk.pushes, "the check announces the two it refused")
}

// A runner that does not know direct uploads sends the bytes to the hub, also
// when the hub offers them.
func TestDirectClient_OldRunnerStillUploadsToTheHub(t *testing.T) {
	d := newDirectRig(t)
	att := newAttachLog(t, anyFile)
	lastService.SetAttacher(att.store)
	r, ctx := d.lease()
	require.NoError(t, d.old.AttachShot(ctx, r.ID.Hex(), "today-390-dark.png", []byte(testPNG)))
	require.NoError(t, d.old.AttachFile(ctx, r.ID.Hex(), "review.md", []byte("# fine")))
	require.Equal(t, []string{"browser-today-390-dark.png", "review.md"}, att.got)
	require.Empty(t, d.desk.store.objs, "nothing went to the store directly")
	require.Empty(t, d.desk.uploads)
}
