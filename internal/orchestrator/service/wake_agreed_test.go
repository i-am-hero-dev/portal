package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A question asked after both models agreed starts a run that is told to ask the other one again.
func TestWake_AQuestionAskedAfterAnAgreement(t *testing.T) {
	s := newWakes(t)
	s.skip += time.Minute
	s.happen(model.Event{Kind: model.EventAgreedAsked, TaskKey: "DEMO-2", Detail: "Q2", Status: taskmodel.StatusHold})
	s.next()
	woke := s.woke()
	assert.Contains(t, woke, "DEMO-2 is held by question Q2, asked after two models had agreed")
	assert.Contains(t, woke, "start_review with kind decision")
}
