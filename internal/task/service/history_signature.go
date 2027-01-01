// Package service — history_signature.go adds to new history entries the id of the person
// who made them, so that another reader does not see "you".
package service

import (
	"context"

	"iamhero.dev/internal/task/model"
)

// signLinks sets the person on link and source entries; none for an agent or the system.
func signLinks(ctx context.Context, log []model.LinkChange) []model.LinkChange {
	id := personID(ctx)
	for i := range log {
		log[i].ByID = id
	}
	return log
}

// signScenarios is signLinks for scenario entries.
func signScenarios(ctx context.Context, log []model.ScenarioChange) {
	id := personID(ctx)
	for i := range log {
		log[i].ByID = id
	}
}

// signDecided signs what answers do to the scenarios; nil when they do nothing.
func signDecided(ctx context.Context, w *model.ScenarioWrite) *model.ScenarioWrite {
	if w != nil {
		signScenarios(ctx, w.Log)
	}
	return w
}
