package service

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

var _ agentevent.ActivityReader = (*Service)(nil)

const (
	// feedLen is how many events the Agent tab lists.
	feedLen = 10
	// beatWindow matches the heartbeat strip: the last 2 hours.
	beatWindow = 2 * time.Hour
	// beatLimit bounds the heartbeat query; a busy agent makes a few events
	// a minute, so 2h stays far below it and the cap only guards abuse.
	beatLimit = 5000
)

// FeedFor loads what the Agent tab shows. Events are linked to the task
// only while a session is bound to it, so a task nobody worked on has an
// empty feed. Read-only.
func (s *Service) FeedFor(ctx context.Context, taskID bson.ObjectID) (model.Feed, error) {
	var feed model.Feed
	recent, err := s.cfg.Storage.RecentEvents(ctx, taskID, "", feedLen)
	if err != nil {
		return feed, fmt.Errorf("load recent events: %w", err)
	}
	for i := range recent {
		feed.Recent = append(feed.Recent, model.Summarize(&recent[i]))
	}
	prompts, err := s.cfg.Storage.RecentEvents(ctx, taskID, model.HookUserPrompt, 1)
	if err != nil {
		return feed, fmt.Errorf("load last prompt: %w", err)
	}
	if len(prompts) > 0 {
		p := model.Summarize(&prompts[0])
		feed.Prompt = &p
	}
	if feed.Beats, err = s.cfg.Storage.EventTimes(ctx, taskID, s.nowFn().Add(-beatWindow), beatLimit); err != nil {
		return feed, fmt.Errorf("load event times: %w", err)
	}
	return feed, nil
}
