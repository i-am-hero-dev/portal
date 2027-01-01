package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/utc"
)

// A mark that stalls holds the answer no longer than its limit, and the filing is started.
func TestFinish_AStalledMarkDoesNotHoldTheResult(t *testing.T) {
	service.ShortMarkTimeout(t, 50*time.Millisecond)
	d := newDesk(t)
	r := d.walking()
	d.results.Mark = func(ctx context.Context, _ *model.Round) error {
		assert.True(t, answerby.Waits(ctx), "the task service keeps the deadline")
		<-ctx.Done()
		return ctx.Err()
	}
	filed := make(chan bson.ObjectID, 1)
	d.results.File = func(_ context.Context, _ string, id bson.ObjectID) error { filed <- id; return nil }
	d.reads(r)
	d.ends(r, nil)
	start := utc.Stopwatch()

	require.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first, found(model.KindDefect, "owner", "S1", "empty-title-accepted"))))

	assert.Less(t, start(), 5*time.Second)
	assert.Equal(t, r.ID, <-filed)
}

// Also a mark that does not end with its context holds the answer no longer than the limit.
func TestFinish_AMarkThatIgnoresItsDeadlineDoesNotHoldTheResult(t *testing.T) {
	service.ShortMarkTimeout(t, 50*time.Millisecond)
	d := newDesk(t)
	r := d.walking()
	release := make(chan struct{})
	defer close(release)
	d.results.Mark = func(context.Context, *model.Round) error { <-release; return nil }
	d.reads(r)
	d.ends(r, nil)

	require.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first, found(model.KindDefect, "owner", "S1", "empty-title-accepted"))))
}
