package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// SetSeat makes a runner's machine the computer the signed-in person works
// at. It moves from the machine it was on.
func (s *Service) SetSeat(ctx context.Context, runnerID string) error {
	person, err := webPerson(ctx)
	if err != nil {
		return err
	}
	id, err := bson.ObjectIDFromHex(runnerID)
	if err != nil {
		return runner.ErrNotFound
	}
	return s.cfg.Storage.SetSeat(ctx, id, person)
}

// webPerson is the signed-in member behind a request. An API token, which an
// agent may hold, has none, and a sign-in limited to some areas must not act
// on machines that belong to all of them.
func webPerson(ctx context.Context) (string, error) {
	person := actor.Person(ctx)
	if person == "" || areascope.From(ctx) != nil {
		return "", errx.Forbidden("only a signed-in member without an area limit can do this")
	}
	return person, nil
}
