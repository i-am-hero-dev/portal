package service

import (
	"context"
	"regexp"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/logctx"
)

var holdKey = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// Wake sets Config.Changed and Config.Refresh of a service that was made without them.
func (s *Service) Wake(changed func(context.Context, string, bson.ObjectID), refresh func(context.Context, string) error) {
	s.cfg.Changed, s.cfg.Refresh = changed, refresh
}

// Announce tells the open pages and has the branch read, for a caller that cannot know
// whether this was done: HoldOnce wakes no page for a key that is known.
func (s *Service) Announce(ctx context.Context, projectID bson.ObjectID) {
	s.markedOnLine(ctx, projectID)
}

// HoldOnce holds a commit for a check of iamhero, once per key. A key that is known changes
// nothing and wakes no page: the answer is its first mark, also one that somebody cleared
// since, so look at Open. Whether the commit waits for a release is for the caller to know.
// It is for code of iamhero only: no token may set a hold of the system.
func (s *Service) HoldOnce(ctx context.Context, projectID bson.ObjectID, in *release.SystemHold) (*model.Mark, error) {
	by := strings.TrimSpace(in.By)
	if !gitsha.Full(in.SHA) || !holdKey.MatchString(in.Key) || by == "" {
		return nil, errx.Validation("a hold of the system needs a full commit sha, a key of up to 64 letters, digits and -, and who sets it")
	}
	m := &model.Mark{
		ProjectID: projectID, Kind: model.KindHold, SHA: in.SHA, Key: in.Key, Reason: in.Reason,
		// By the system: an orchestrator run may end only what an agent set.
		ByID: by, ByName: by, ByType: actor.TypeSystem, At: s.now(),
	}
	if err := oneLine(m); err != nil {
		return nil, err
	}
	stored, added, err := s.cfg.Marks.AddOnce(ctx, m)
	if err != nil {
		return nil, err
	}
	if added {
		logctx.L(ctx, s.cfg.Logger).Info("release: commit held by the system", zap.String("sha", stored.SHA), zap.String("by", by), zap.String("key", in.Key))
		s.markedOnLine(ctx, projectID)
	}
	return stored, nil
}
