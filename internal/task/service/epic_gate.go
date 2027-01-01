package service

import (
	"context"

	"iamhero.dev/internal/task/model"
)

// EpicGate tells which QA findings keep an epic from being done; internal/epicqa implements
// it. The epic is the one as the caller read it: the answers to its gaps are on it. An error
// is no answer, never "nothing blocks". ctx carries the tenant.
type EpicGate interface {
	Blockers(ctx context.Context, epic *model.Task) ([]model.QABlocker, error)
}
