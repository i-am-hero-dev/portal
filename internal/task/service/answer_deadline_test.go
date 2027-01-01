package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
)

// A step that drops the deadline by itself lets a caller that waits by it wait without limit.
func TestNoStepDropsTheAnswerDeadline(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "after_store.go" { // it sets a limit
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		assert.NotContains(t, string(src), "context.WithoutCancel(", "%s: use answerby.PastRequest", name)
	}
}

// The publication and the callback after a changed hold keep the deadline of the effects.
func TestSettleHold_KeepsTheAnswerDeadline(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), TenantID: "tenant-1", Key: "DEMO-1", Status: model.StatusHold, HeldFrom: model.StatusReview}
	st, holds, pub := mocks.NewStorage(t), mocks.NewHolds(t), eventmocks.NewPublisher(t)
	st.EXPECT().FindByID(mock.Anything, tk.ID).Return(tk, nil)
	st.EXPECT().Update(mock.Anything, tk).Return(nil).Once()
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(nil, nil)
	limited := map[string]bool{}
	pub.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *eventmodel.Event) error {
		_, limited["publication"] = ctx.Deadline()
		return nil
	}).Once()
	s := &TaskService{storage: st, holds: holds, publisher: pub, log: zap.NewNop()}
	s.SetHoldEnded(func(ctx context.Context, _ bson.ObjectID) error {
		_, limited["callback"] = ctx.Deadline()
		return nil
	})
	ctx, cancel := context.WithTimeout(answerby.With(testCtx()), time.Minute)
	defer cancel()

	_, err := s.SettleHold(ctx, tk.ID)

	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"publication": true, "callback": true}, limited)
}
