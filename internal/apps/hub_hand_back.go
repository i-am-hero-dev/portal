package apps

import (
	"go.uber.org/zap"

	deliverysvc "iamhero.dev/internal/delivery/service"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// setHandBackGate refuses the move to review of a task whose back is not fixed.
func setHandBackGate(ses *mg.Session, tasks *tasksvc.TaskService, log *zap.Logger) {
	tasks.SetHandBackGate(&task.BackGate{
		Comments: task.CommentsOf(taskstore.NewCommentMongoStorage(ses, log)),
		Heads:    deliverysvc.Commits{Storage: deliverystore.New(ses)},
		History:  tasks.DescriptionHistory,
	})
}
