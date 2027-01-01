package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The old holder is told that its claim was released, unless it has the task again.
func TestTaskService_AnnounceWaitRelease_TellsTheOldHolder(t *testing.T) {
	for name, c := range map[string]struct {
		holder string // of the claim that the task has now, "" for none
		told   bool
	}{
		"nobody has it":          {"", true},
		"another session has it": {"key1#1-3-4", true},
		"it took it again":       {"key1#1-2-3", false},
	} {
		t.Run(name, func(t *testing.T) {
			k := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-21"}
			if c.holder != "" {
				k.Claim = &model.Claim{ActorID: c.holder, ExpiresAt: utc.Now().Add(time.Hour)}
			}
			release := &model.WaitRelease{ID: bson.NewObjectID(), HolderID: "key1#1-2-3", SessionID: "s1"}
			storage, pub := mocks.NewStorage(t), eventmocks.NewPublisher(t)
			storage.EXPECT().FindByID(mock.Anything, k.ID).Return(k, nil)
			pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)
			notices := mocks.NewReleaseNotices(t)
			if c.told {
				notices.EXPECT().ClaimReleased(mock.Anything, release.ID, "s1", release.Notice(k.Key)).Return(nil).Once()
			}
			watcher := struct {
				*mocks.Watcher
				*mocks.ReleaseNotices
			}{mocks.NewWatcher(t), notices}
			svc := &TaskService{storage: storage, publisher: pub, watcher: watcher, log: zap.NewNop()}
			require.NoError(t, svc.AnnounceWaitRelease(testCtx(), k.ID, release))
		})
	}
}
