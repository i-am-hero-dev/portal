package automerge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/tenant"
)

// BuildEvents wakes the auto-merge for a build that the owner asked for. It reads the stream,
// so that the request that asks waits for no Temporal.
type BuildEvents struct {
	Records interface {
		Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error)
	}
	Start  Again
	Pauses []time.Duration // nil = scenarioPauses
}

// On handles a change of a delivery record.
func (s *BuildEvents) On(ctx context.Context, evt *eventmodel.Event) error {
	var p map[string]string
	if err := json.Unmarshal(evt.Data, &p); err != nil {
		return fmt.Errorf("read the task of an event: %w", err)
	}
	id, err := bson.ObjectIDFromHex(p["taskID"])
	if evt.TenantID == "" || p[delivery.BuildAskedKey] == "" || err != nil {
		return nil //nolint:nilerr // about no build: a second try would not find one either
	}
	ctx = tenant.Set(ctx, evt.TenantID)
	pauses := s.Pauses
	if pauses == nil {
		pauses = scenarioPauses
	}
	for _, pause := range pauses {
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(pause):
		}
		if err = s.wake(ctx, id); err == nil {
			return nil
		}
	}
	return err
}

func (s *BuildEvents) wake(ctx context.Context, taskID bson.ObjectID) error {
	rec, err := s.Records.Find(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	var failed []error
	for i := range rec.Builds {
		b := &rec.Builds[i]
		if b.State != model.BuildAsked {
			continue
		}
		req := delivery.AutoMergeRequest{TenantID: tenant.MustGet(ctx), ProjectID: rec.ProjectID, TaskID: rec.TaskID,
			TaskKey: rec.TaskKey, Repo: strings.ToLower(b.Repo), PR: b.Number, SHA: b.SHA}
		if err = s.Start.Again(ctx, req); err != nil {
			failed = append(failed, fmt.Errorf("wake the auto-merge for a build of PR #%d: %w", b.Number, err))
		}
	}
	return errors.Join(failed...)
}
