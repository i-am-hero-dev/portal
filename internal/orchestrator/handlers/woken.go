package handlers

import (
	"context"

	"github.com/a-h/templ"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/views"
)

// Woken shows on the page of a run what woke the orchestrator.
type Woken struct {
	Runs interface {
		Woke(ctx context.Context, runID bson.ObjectID) (*model.Log, error)
	}
}

// WokenBy implements the WokenBy of the runner pages.
func (w Woken) WokenBy(ctx context.Context, runID bson.ObjectID) (templ.Component, error) {
	log, err := w.Runs.Woke(ctx, runID)
	if err != nil {
		return nil, err
	}
	return views.RunWokenBy(log), nil
}
