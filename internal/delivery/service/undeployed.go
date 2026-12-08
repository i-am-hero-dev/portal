package service

import (
	"context"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// DefaultEnv is the environment asked about when none is given.
const DefaultEnv = model.EnvProduction

// Undeployed lists the project's merged work that is not live in env.
func (s *Service) Undeployed(ctx context.Context, projectID bson.ObjectID, env string) ([]model.Delivery, error) {
	env = strings.ToLower(strings.TrimSpace(env))
	if env == "" {
		env = DefaultEnv
	}
	if !envRe.MatchString(env) {
		return nil, errx.Validation("env must be 1-32 characters: a-z, 0-9, - or _")
	}
	// A project outside an area-limited caller's areas has no undeployed list
	// for them: answer as if it did not exist (HERO-264).
	if sc := areascope.From(ctx); sc != nil && !slices.Contains(sc.ProjectIDs, projectID) {
		return nil, errx.NotFound("project not found")
	}
	return s.cfg.Storage.Undeployed(ctx, projectID, env)
}
