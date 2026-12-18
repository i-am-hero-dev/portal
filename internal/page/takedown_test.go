package page

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

var html = []byte("<html>ok</html>")

func TestTakedown_PageSwitchedOffAnswersNotFoundAndCanComeBack(t *testing.T) {
	s := newSvc(t)
	ctx := ctxFor("td-A")
	p, err := s.create(ctx, bson.ObjectID{}, "", "public one", html)
	require.NoError(t, err)

	_, err = s.DisablePage(context.Background(), p.Slug, "reported as phishing")
	require.NoError(t, err)
	_, err = s.BySlug(context.Background(), p.Slug)
	require.ErrorIs(t, err, ErrNotFound, "the pages host must not serve it")

	// The owner of the page still sees the record, marked.
	mine, err := s.Get(ctx, p.ID.Hex())
	require.NoError(t, err)
	require.NotNil(t, mine.DisabledAt)

	list, err := s.ListTakedowns(context.Background())
	require.NoError(t, err)
	var found bool
	for _, td := range list {
		if td.Scope == ScopePage && td.Value == p.Slug {
			found = true
			assert.Equal(t, "reported as phishing", td.Reason)
		}
	}
	assert.True(t, found)

	require.NoError(t, s.EnablePage(context.Background(), p.Slug))
	_, err = s.BySlug(context.Background(), p.Slug)
	require.NoError(t, err)
}

func TestTakedown_UnknownSlugAndLongReasonAreRefused(t *testing.T) {
	s := newSvc(t)
	_, err := s.DisablePage(context.Background(), "not-a-slug", "")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.DisablePage(context.Background(), newSlug(), "")
	require.ErrorIs(t, err, ErrNotFound)
	long := make([]rune, maxReason+1)
	for i := range long {
		long[i] = 'a'
	}
	_, err = s.DisablePage(context.Background(), newSlug(), string(long))
	require.Error(t, err)
	require.ErrorContains(t, err, "300")
}

func TestTakedown_AccountOffHidesPagesAndBlocksPublishing(t *testing.T) {
	s := newSvc(t)
	a, b := ctxFor("td-acct-A"), ctxFor("td-acct-B")
	pa1, err := s.create(a, bson.ObjectID{}, "", "a1", html)
	require.NoError(t, err)
	pa2, err := s.create(a, bson.ObjectID{}, "", "a2", html)
	require.NoError(t, err)
	pb, err := s.create(b, bson.ObjectID{}, "", "b1", html)
	require.NoError(t, err)

	// One page was already switched off on its own: it must stay off later.
	_, err = s.DisablePage(context.Background(), pa2.Slug, "single")
	require.NoError(t, err)

	n, err := s.DisableAccount(context.Background(), "td-acct-A", "abuse")
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "only the page that was still on goes dark now")
	_, err = s.BySlug(context.Background(), pa1.Slug)
	require.ErrorIs(t, err, ErrNotFound)
	_, err = s.BySlug(context.Background(), pb.Slug)
	require.NoError(t, err, "another account is untouched")

	_, err = s.create(a, bson.ObjectID{}, "", "a3", html)
	require.ErrorIs(t, err, ErrAccountDisabled)
	_, err = s.create(b, bson.ObjectID{}, "", "b2", html)
	require.NoError(t, err)

	back, err := s.EnableAccount(context.Background(), "td-acct-A")
	require.NoError(t, err)
	assert.EqualValues(t, 1, back)
	_, err = s.BySlug(context.Background(), pa1.Slug)
	require.NoError(t, err)
	_, err = s.BySlug(context.Background(), pa2.Slug)
	require.ErrorIs(t, err, ErrNotFound, "the single switch-off stays")
	_, err = s.create(a, bson.ObjectID{}, "", "a3", html)
	require.NoError(t, err)
}

// fakeLimiter allows limit calls per key and says how long to wait after.
type fakeLimiter struct {
	limit int
	seen  map[string]int
}

func (f *fakeLimiter) Allow(_ context.Context, key string, _ int, _ time.Duration) (bool, time.Duration, error) {
	if f.seen == nil {
		f.seen = map[string]int{}
	}
	f.seen[key]++
	if f.seen[key] > f.limit {
		return false, 7 * time.Minute, nil
	}
	return true, 0, nil
}

func TestCreate_UploadBrakePerAccount(t *testing.T) {
	s := newSvc(t)
	s.WithLimiter(&fakeLimiter{limit: 2})
	a, b := ctxFor("brake-A"), ctxFor("brake-B")
	for i := 0; i < 2; i++ {
		_, err := s.create(a, bson.ObjectID{}, "", "p", html)
		require.NoError(t, err)
	}
	_, err := s.create(a, bson.ObjectID{}, "", "p", html)
	var e *errx.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, errx.KindRateLimited, e.Kind())
	assert.Contains(t, err.Error(), "an hour")
	assert.Contains(t, err.Error(), "8 minutes")
	_, err = s.create(b, bson.ObjectID{}, "", "p", html)
	require.NoError(t, err, "another account has its own count")
}

// Uploads that each fit alone, sent at the same moment, must not pass the
// storage cap together.
func TestCreate_ConcurrentUploadsStayUnderStorageCap(t *testing.T) {
	s := newSvc(t)
	s.WithEntitlements(quotaStub{svc: s, capBytes: 100})
	ctx := ctxFor("race-bytes")
	body := make([]byte, 30)
	var wg sync.WaitGroup
	var ok atomic.Int32
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.create(ctx, bson.ObjectID{}, "", "p", body); err == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	used, err := s.StorageUsed(ctx)
	require.NoError(t, err)
	assert.LessOrEqual(t, used, int64(100), "stored bytes must never pass the cap")
	assert.EqualValues(t, 3, ok.Load(), "exactly the uploads that fit")
	assert.EqualValues(t, int64(ok.Load())*30, used)

	// The lock is given back once every upload ended.
	n, err := s.locks().CountDocuments(context.Background(), bson.D{{Key: "tenantID", Value: "race-bytes"}})
	require.NoError(t, err)
	assert.Zero(t, n, "no lock is left behind")
}

// The page-count caps hold under the same race.
func TestCreate_ConcurrentUploadsStayUnderPageCap(t *testing.T) {
	s := newSvc(t)
	ctx := ctxFor("race-count")
	task := bson.NewObjectID()
	var wg sync.WaitGroup
	for i := 0; i < MaxPerTask*2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.create(ctx, task, "HERO-1", "p", html) //nolint:errcheck // refusals are expected
		}()
	}
	wg.Wait()
	list, err := s.List(ctx, task)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(list), MaxPerTask)
	assert.Len(t, list, MaxPerTask, "the cap is filled, not undershot")
}

// storeSpy wraps the blob store and remembers which objects exist.
type storeSpy struct {
	Blobs
	mu   sync.Mutex
	keys map[string]bool
}

func newSpy(b Blobs) *storeSpy { return &storeSpy{Blobs: b, keys: map[string]bool{}} }

func (b *storeSpy) Put(ctx context.Context, key string, data []byte) error {
	b.mu.Lock()
	b.keys[key] = true
	b.mu.Unlock()
	return b.Blobs.Put(ctx, key, data)
}

func (b *storeSpy) Delete(ctx context.Context, key string) error {
	b.mu.Lock()
	delete(b.keys, key)
	b.mu.Unlock()
	return b.Blobs.Delete(ctx, key)
}

func (b *storeSpy) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.keys)
}

// An upload the caps refuse leaves no object in the store.
func TestCreate_RefusedUploadLeavesNoObject(t *testing.T) {
	s := newSvc(t)
	spy := newSpy(s.blobs)
	s.blobs = spy
	s.WithEntitlements(quotaStub{svc: s, capBytes: 10})
	_, err := s.create(ctxFor("spy-cap"), bson.ObjectID{}, "", "p", make([]byte, 30))
	require.Error(t, err)
	assert.Zero(t, spy.count(), "the object of a refused page is deleted again")
}

// A holder that sleeps past its lease cannot insert: its page is taken back
// out and its object deleted, while the next holder takes the lock over and
// inserts.
func TestCreate_HolderPastItsLeaseCannotInsert(t *testing.T) {
	s := newSvc(t)
	spy := newSpy(s.blobs)
	s.blobs = spy
	s.lease = 150 * time.Millisecond
	ctx := ctxFor("lease-1")

	slow := make(chan error, 1)
	s.beforeFence = func() { time.Sleep(400 * time.Millisecond) } // longer than the lease
	go func() {
		_, err := s.create(ctx, bson.ObjectID{}, "", "slow", html)
		slow <- err
	}()
	time.Sleep(100 * time.Millisecond) // the slow holder has inserted and is sleeping

	// The second holder waits for the lease to run out, takes the lock over
	// and stores its page. (A copy of the service: the pause is the first one's.)
	fast := *s
	fast.beforeFence = nil
	p2, err := fast.create(ctx, bson.ObjectID{}, "", "fast", html)
	require.NoError(t, err)

	require.ErrorIs(t, <-slow, ErrLeaseLost)
	list, err := s.ListPublic(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1, "only the second holder's page is stored")
	assert.Equal(t, p2.ID, list[0].ID)
	assert.Equal(t, 1, spy.count(), "the slow holder's object is gone")
}

// If the record cannot be taken back out after a lost lock, its object stays:
// a record with its bytes is safe, a record without them is broken. When the
// record is removed, the object goes too.
func TestCreate_LostFenceKeepsTheObjectWhenTheRecordStays(t *testing.T) {
	for _, tc := range []struct {
		name       string
		failDelete bool
		wantObject int
		wantRecord int
	}{
		{"record delete fails: both stay", true, 1, 1},
		{"record delete works: both go", false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSvc(t)
			spy := newSpy(s.blobs)
			s.blobs = spy
			s.lease = 100 * time.Millisecond
			ctx := ctxFor("fence-" + tc.name)
			s.beforeFence = func() { time.Sleep(300 * time.Millisecond) } // past the lease
			// Another holder takes the lock over while this one sleeps.
			go func() {
				time.Sleep(150 * time.Millisecond)
				_, _, _ = s.lock(ctx, "fence-"+tc.name) //nolint:errcheck // only the takeover matters
			}()
			if tc.failDelete {
				s.dropRecord = func(context.Context, bson.ObjectID) error { return errors.New("mongo is down") }
			}
			_, err := s.create(ctx, bson.ObjectID{}, "", "p", html)
			require.Error(t, err)
			assert.Equal(t, tc.wantObject, spy.count())
			list, lerr := s.ListPublic(ctx)
			require.NoError(t, lerr)
			assert.Len(t, list, tc.wantRecord)
		})
	}
}

// Whatever an insert error means, the object stays: the write may have landed
// (a timeout after it) and a lookup could race an insert still in flight. A
// kept orphan only costs storage. Refusals before the insert still remove the
// object (TestCreate_RefusedUploadLeavesNoObject).
func TestCreate_EveryInsertErrorKeepsTheObject(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write bool // the record lands although the insert errors
	}{
		{"error after the write landed", true},
		{"error, nothing written", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSvc(t)
			spy := newSpy(s.blobs)
			s.blobs = spy
			s.insert = func(ctx context.Context, p *Page) error {
				if tc.write {
					if _, err := s.coll.InsertOne(ctx, p); err != nil {
						return err
					}
				}
				return errors.New("i/o timeout")
			}
			_, err := s.create(ctxFor("ins-"+tc.name), bson.ObjectID{}, "", "p", html)
			require.Error(t, err)
			assert.Equal(t, 1, spy.count(), "the object is kept")
		})
	}
}
