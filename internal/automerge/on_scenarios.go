package automerge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/tenant"
)

// scenariosPanel marks the updates of a task that change its scenarios, their answers or
// their verdicts.
const scenariosPanel = "scenarios"

// scenarioPauses are the waits before each try: a failed event does not come again.
var scenarioPauses = []time.Duration{0, time.Second, 5 * time.Second}

// ScenarioEvents has the open pull requests of a task looked at after its scenarios changed,
// for one that is held for them. The look is that of the sweep, which sends a task back only
// while an ok stands: a report or a verdict says nothing new about an old red check.
type ScenarioEvents struct {
	Records interface {
		Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error)
	}
	Start interface {
		// Look, see Starter.Look: a look that began before the change does not take it over.
		Look(ctx context.Context, req delivery.AutoMergeRequest, pass string) error
	}
	Pauses []time.Duration // nil = scenarioPauses
}

// On handles a task.updated event.
func (s *ScenarioEvents) On(ctx context.Context, evt *eventmodel.Event) error {
	if evt.TenantID == "" || !slices.Contains(evt.Meta.TaskPanels, scenariosPanel) {
		return nil
	}
	var p struct {
		ID     string `json:"id"`
		TaskID string `json:"taskID"`
	}
	if err := json.Unmarshal(evt.Data, &p); err != nil {
		return fmt.Errorf("read the task of an event: %w", err)
	}
	if p.TaskID == "" {
		p.TaskID = p.ID
	}
	id, err := bson.ObjectIDFromHex(p.TaskID)
	if err != nil {
		return nil //nolint:nilerr // an event about no task: a second try would not find one either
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
		if err = s.look(ctx, id, evt.EventID); err == nil {
			return nil
		}
	}
	return err
}

// look asks for all of them again when one failed: two looks at one head are safe.
func (s *ScenarioEvents) look(ctx context.Context, taskID bson.ObjectID, pass string) error {
	rec, err := s.Records.Find(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	var failed []error
	for _, req := range requests(ctx, rec) {
		if err = s.Start.Look(ctx, req, pass); err != nil {
			failed = append(failed, fmt.Errorf("look at PR #%d of %s after its scenarios changed: %w", req.PR, rec.TaskKey, err))
		}
	}
	return errors.Join(failed...)
}
