//go:build integration

package storage_test

import (
	"slices"
	"strings"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

type coreQuery struct {
	since, until        time.Time
	sessions, reviewers []string
}

func (r *handRig) coreEvents(q coreQuery) []model.Event {
	r.t.Helper()
	out, err := r.events.Between(r.ctx, &orchestrator.EventQuery{
		ProjectID: r.project, ProjectKey: "DEMO", Since: q.since, Until: q.until, Sessions: q.sessions, Reviewers: q.reviewers,
	})
	require.NoError(r.t, err)
	return out
}

// coreSee names each event as "kind key" and what tells it apart.
func (r *handRig) coreSee(q coreQuery) []string {
	r.t.Helper()
	var out []string
	for _, e := range r.coreEvents(q) {
		words := []string{string(e.Kind), e.TaskKey, e.SessionID}
		switch e.Kind {
		case model.EventAnswer, model.EventVerdict, model.EventRead:
			words = append(words, e.Detail)
		case model.EventClosed, model.EventBack:
			words = append(words, e.Status)
		}
		out = append(out, strings.Join(slices.DeleteFunc(words, func(s string) bool { return s == "" }), " "))
	}
	return out
}

// coreHas: one of the events starts with these words.
func coreHas(got []string, want string) bool {
	return slices.ContainsFunc(got, func(s string) bool { return s == want || strings.HasPrefix(s, want+" ") })
}

// coreKind returns the events of one kind.
func (r *handRig) coreKind(q coreQuery, kind model.EventKind) []model.Event {
	r.t.Helper()
	return slices.DeleteFunc(r.coreEvents(q), func(e model.Event) bool { return e.Kind != kind })
}

// coreInReview stores a task that was handed over for review at a moment.
func (r *handRig) coreInReview(key string, at time.Time) *taskmodel.Task {
	return r.put(key, taskmodel.StatusReview, "", func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedBy: "bob", ChangedAt: at}}
	})
}

// coreTold records an own run that looked after at and was told of one thing.
func (r *handRig) coreTold(at time.Time, done bool, reason model.Reason) {
	r.insert("orchestrator_runs", bson.M{
		"tenantID": r.tenant, "projectID": r.project, "runID": bson.NewObjectID(), "role": model.RoleOrchestrator, "at": at, "through": at,
		"log": model.NewLog([]model.Reason{reason}), "done": done,
	})
}
