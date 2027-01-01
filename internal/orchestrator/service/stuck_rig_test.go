package service_test

import (
	"strings"
	"time"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// stuckNobody is what the heartbeat finds of a task in progress that nobody works on.
func stuckNobody(key string, at time.Time) model.Event {
	return model.Event{Kind: model.EventNobody, TaskKey: key, Status: taskmodel.StatusInProgress, At: at}
}

func stuckUnreviewed(key string, at time.Time) model.Event {
	return model.Event{Kind: model.EventUnreviewed, TaskKey: key, Status: taskmodel.StatusReview, At: at}
}

// stuckUnclosed: a task with its ok; detail is what is missing, "" when nothing is.
func stuckUnclosed(key, detail string, at time.Time) model.Event {
	return model.Event{Kind: model.EventUnclosed, TaskKey: key, Detail: detail, Status: taskmodel.StatusReview, At: at}
}

func stuckClosed(key string, at time.Time) model.Event {
	return model.Event{Kind: model.EventClosed, TaskKey: key, Status: taskmodel.StatusDone, At: at, ClosedAt: at}
}

// stuckHandOver stores a hand-over that happens now.
func (s *ticker) stuckHandOver(key string) {
	s.happen(model.Event{Kind: model.EventReview, TaskKey: key, Status: taskmodel.StatusReview})
}

// stuckWhy is the end of the message: what woke the run.
func stuckWhy(prompt string) string {
	_, why, _ := strings.Cut(prompt, "What woke you: ")
	return why
}
