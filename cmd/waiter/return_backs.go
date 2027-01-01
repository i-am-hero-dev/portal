package main

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverysvc "iamhero.dev/internal/delivery/service"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/task"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// returnBacks sends back what was handed to review again without fixing its back.
func returnBacks(ses *mg.Session, tasks task.Service, comments task.CommentService, github delivery.PRHeads, log *zap.Logger) func(context.Context) error {
	history, records := taskstore.NewDescriptionHistoryMongoStorage(ses), deliverystore.New(ses)
	var heads task.OpenHeads = deliverysvc.Commits{Storage: records}
	if github != nil { // nil without the GitHub App: then only the stored heads are known
		heads = deliverysvc.LiveHeads{Storage: records, GitHub: github}
	}
	stored := taskstore.NewMongoStorage(ses, log)
	r := &task.ReturnBacks{
		InReview: stored.FindInReviewAnywhere,
		Returned: stored.FindReturnedAnywhere(task.ReturnActorID),
		Tasks:    tasks,
		Gate: task.BackGate{
			Comments: comments,
			Heads:    heads,
			History:  task.HistoryOf(history),
		},
	}
	return r.Run
}
