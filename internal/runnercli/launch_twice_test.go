package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
	"iamhero.dev/pkg/utc"
)

func TestGit_SaysThatItsTimeWasOver(t *testing.T) {
	ctx := context.WithValue(t.Context(), gitTimeKey{}, time.Nanosecond)
	_, err := Git(ctx, t.TempDir(), "version")
	require.ErrorContains(t, err, "git version stopped after 1ns")
}

// The reason that the hub gets is cut: with real paths it still says why.
func TestFindCommit_SaysWhyWithinTheReason(t *testing.T) {
	w := &Workspace{Cfg: &Config{DataDir: t.TempDir(), Repos: map[string]string{"acme/some-long-name": gitRepo(t)}}}
	ctx := context.WithValue(t.Context(), gitTimeKey{}, time.Nanosecond)
	late := copyGit(ctx, t.TempDir(), nil, "clone", strings.Repeat("/a/long/path", 30))
	_, _, err := w.findCommit(t.Context(), &proto.Run{ID: "r", ReviewCommit: strings.Repeat("a", 40), Repos: []string{"acme/some-long-name"}, NotCloned: []string{"acme/some-long-name"}, NotClonedWhy: []error{fmt.Errorf("acme/some-long-name: clone acme/some-long-name: %w", late)}})
	require.Contains(t, trimReason(notFilled(err).Error()), "git clone stopped after 1ns")

	// Git itself says no, with two long paths in its command and one in its words.
	for _, root := range []string{t.TempDir(), "/Volumes/Work Disk"} {
		saysNo(t, w, filepath.Join(root, strings.Repeat("a-long-folder/", 13)))
	}
}

func saysNo(t *testing.T, w *Workspace, long string) {
	t.Helper()
	from, to := filepath.Join(long, "shop.git"), filepath.Join(t.TempDir(), long, "acme__shop")
	no := copyGit(t.Context(), t.TempDir(), nil, "clone", "--quiet", "--no-hardlinks", from, to)
	require.ErrorContains(t, no, from, "the log has the whole command")
	_, _, err := w.findCommit(t.Context(), &proto.Run{ID: "r", ReviewCommit: strings.Repeat("a", 40), Repos: []string{"acme/some-long-name"}, NotCloned: []string{"acme/some-long-name"}, NotClonedWhy: []error{fmt.Errorf("acme/some-long-name: clone acme/some-long-name: %w", no)}})
	said := trimReason(notFilled(err).Error())
	require.Contains(t, said, "could not copy acme/some-long-name: ")
	require.Contains(t, said, "git clone: exit status 128: fatal: repository '.../shop.git' does not exist")
}

// The hub stops the run while it waits for the copies of other reviews.
func TestFillReview_StoppedMeanwhile(t *testing.T) {
	copySlot <- struct{}{}
	defer func() { <-copySlot }()
	l := &Loop{Hub: stoppingHub(t), Cfg: &Config{DataDir: t.TempDir(), Repos: map[string]string{"acme/shop": gitRepo(t)}}, Log: zap.NewNop(), Beat: 10 * time.Millisecond}
	err := l.fillReview(t.Context(), &proto.Run{ID: "r", TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "abcdef1"}, t.TempDir())
	require.ErrorIs(t, err, errStoppedEarly)
	require.False(t, canLaunchAgain(err))
}

// stoppingHub ends the run at the first heartbeat.
func stoppingHub(t *testing.T) *mocks.Transport {
	t.Helper()
	return hubMock(t, hubScript{report: func(context.Context, string, *proto.Report) (*proto.ReportReply, error) {
		return &proto.ReportReply{Cancel: true}, nil
	}})
}

func TestLaunchTwice(t *testing.T) {
	fetch := fmt.Errorf("%w: fetch failed", errNotFilled)
	for name, c := range map[string]struct {
		errs  []error // of each launch
		hub   Transport
		other bool // the run reviews no commit
		tries int
	}{
		"started at once":                 {errs: []error{nil}, tries: 1},
		"a fetch error":                   {errs: []error{fetch, nil}, tries: 2},
		"the agent was not ready":         {errs: []error{fmt.Errorf("%w: late", errNotAttached), nil}, tries: 2},
		"twice":                           {errs: []error{fetch, errors.Join(fetch, os.ErrNotExist)}, tries: 2},
		"stopped by the hub meanwhile":    {errs: []error{fetch}, hub: stoppingHub(t), tries: 1},
		"its agent may still be there":    {errs: []error{errors.Join(errNotAttached, errNotRolledBack)}, tries: 1},
		"it may have its message already": {errs: []error{errors.New("send Codex first turn")}, tries: 1},
		"no review of a commit":           {errs: []error{fetch}, other: true, tries: 1},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				if c.hub == nil {
					c.hub = (&fakeHub{}).mock(t)
				}
				r := &proto.Run{ID: runA, Repos: []string{"acme/shop"}, ReviewCommit: "abcdef1"}
				if c.other {
					r.ReviewCommit = ""
				}
				l, start, tries := &Loop{Hub: c.hub, Cfg: &Config{DataDir: dir}, Log: zap.NewNop(), Beat: 20 * time.Second}, utc.Now(), 0
				err := l.launchTwice(t.Context(), r, func(_ context.Context, got *proto.Run) error {
					assert.Equal(t, r, got, "the same commit, and nothing of the first try")
					if tries == 1 {
						assert.Equal(t, time.Minute, utc.Now().Sub(start))
					}
					got.NotCloned, got.ReviewCommit = []string{"acme/shop"}, "changed"
					tries++
					return c.errs[tries-1]
				})
				assert.Equal(t, c.tries, tries)
				assert.Equal(t, c.errs[c.tries-1], err)
			})
		})
	}
}
