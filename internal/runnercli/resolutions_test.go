package runnercli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// A conflict that is settled by taking one side wholesale must show, an earlier merge not.
func TestResolve_ShowsWhatTheMergeResolved(t *testing.T) {
	origin, checkout := github(t)
	commitFile(t, origin, "price.txt", "price 1\n", "price")
	run(t, origin, "checkout", "-q", "-b", "work")
	commitFile(t, origin, "price.txt", "price of the task\n", "task")
	run(t, origin, "checkout", "-q", "main")
	commitFile(t, origin, "price.txt", "price of main\n", "main")
	run(t, origin, "checkout", "-q", "work")
	conflict := exec.Command("git", "-c", "user.name=a", "-c", "user.email=a@example.com", "merge", "-q", "main")
	conflict.Dir = origin
	require.Error(t, conflict.Run())
	run(t, origin, "checkout", "--ours", "price.txt")
	run(t, origin, "add", ".")
	run(t, origin, "commit", "-q", "-m", "merge main")
	merged := run(t, origin, "rev-parse", "HEAD")
	commitFile(t, origin, "other.txt", "x\n", "more")
	run(t, origin, "checkout", "-q", "main")
	commitFile(t, origin, "new.txt", "y\n", "main again")
	run(t, origin, "checkout", "-q", "work")
	run(t, origin, "merge", "-q", "--no-edit", "main")
	clean := run(t, origin, "rev-parse", "HEAD")
	run(t, checkout, "fetch", "-q", "origin")
	l := newLoop(t, nil)
	l.Work = newWorkspace(t, checkout)
	resolve := func(sha string) *proto.ResolutionReport {
		return l.resolve(context.Background(), &proto.ResolutionJob{ID: bson.NewObjectID().Hex(), Lease: 2, Repo: "alice/portal", SHA: sha})
	}

	got := resolve(merged)
	require.Equal(t, proto.ResolutionPatch, got.Outcome)
	assert.EqualValues(t, 2, got.Lease)
	assert.Contains(t, got.Patch, "-price of main")
	assert.NotContains(t, got.Patch, "new.txt")
	assert.Equal(t, proto.ResolutionNone, resolve(clean).Outcome, "git made this merge by itself")
	assert.Equal(t, proto.ResolutionUnavailable, resolve(strings.Repeat("ab", 20)).Outcome, "no such commit")

	run(t, origin, "checkout", "-q", "-b", "big", "main")
	commitFile(t, origin, "big.txt", strings.Repeat("task\n", 5000), "big task")
	run(t, origin, "checkout", "-q", "-b", "big-main", "main")
	commitFile(t, origin, "big.txt", strings.Repeat("main\n", 5000), "big main")
	large := exec.Command("git", "-c", "user.name=a", "-c", "user.email=a@example.com", "merge", "-q", "big")
	large.Dir = origin
	require.Error(t, large.Run())
	run(t, origin, "checkout", "--ours", "big.txt")
	run(t, origin, "add", ".")
	run(t, origin, "commit", "-q", "-m", "merge big")
	too := run(t, origin, "rev-parse", "HEAD")
	run(t, checkout, "fetch", "-q", "origin")
	assert.Equal(t, proto.ResolutionTooLong, resolve(too).Outcome)
}

// The hub misses the first report, then the runner is revoked.
func TestResolutions_TheReportIsSentAgain(t *testing.T) {
	hub := mocks.NewResolutionHub(t)
	id := bson.NewObjectID().Hex()
	hub.EXPECT().LeaseResolution(mock.Anything).Return(&proto.ResolutionJob{ID: id, Lease: 1, Repo: "alice/portal", SHA: "no"}, nil).Once()
	hub.EXPECT().LeaseResolution(mock.Anything).Return(nil, ErrRevoked).Once()
	want := &proto.ResolutionReport{Lease: 1, Outcome: proto.ResolutionUnavailable}
	hub.EXPECT().ReportResolution(mock.Anything, id, want).Return(errors.New("no answer")).Once()
	hub.EXPECT().ReportResolution(mock.Anything, id, want).Return(nil).Once()
	l := newLoop(t, struct {
		*mocks.Transport
		*mocks.ResolutionHub
	}{mocks.NewTransport(t), hub})

	l.resolutions(t.Context()) // ends when the runner is revoked
}

func TestResolutions_NoCloneOnAFullDisk(t *testing.T) {
	l := newLoop(t, struct {
		*mocks.Transport
		*mocks.ResolutionHub
	}{mocks.NewTransport(t), mocks.NewResolutionHub(t)}) // asked for nothing
	for _, full := range []string{l.Cfg.DataDir, os.TempDir()} { // either disk
		l.Doctor = fakeDoctor(1000, nil)
		l.Doctor.FreeGB = func(dir string) (float64, error) {
			if dir == full {
				return 0, nil
			}
			return 1000, nil
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		l.resolutions(ctx)
		cancel()
	}
}
