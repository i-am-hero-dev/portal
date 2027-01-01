package service

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

func hasBound(bound []model.Session, taskID bson.ObjectID) bool {
	for i := range bound {
		if bound[i].TaskID != nil && *bound[i].TaskID == taskID {
			return true
		}
	}
	return false
}

// withoutTranscript lists the sessions bound to the task that have no row in
// list: every session holding a task must be visible on its Sessions tab, so
// the owner's "Open session" always lands on something. The row carries what
// the hook events know (machine, first and last event, liveness) and says
// there is no transcript to read.
func (s *TranscriptService) withoutTranscript(list []model.SessionSummary, bound []model.Session, taskID bson.ObjectID) []model.SessionSummary {
	have := make(map[string]bool, len(list))
	for i := range list {
		have[list[i].SessionID] = true
	}
	var out []model.SessionSummary
	for i := range bound {
		b := &bound[i]
		if b.TaskID == nil || *b.TaskID != taskID || have[b.SessionID] {
			continue
		}
		out = append(out, model.SessionSummary{
			SessionID: b.SessionID, Machine: b.Machine, Cwd: b.Cwd,
			StartedAt: b.CreatedAt, LastAt: b.LastEventAt,
			State: model.SessionState(b, s.nowFn()), NoTranscript: true,
		})
	}
	return out
}
