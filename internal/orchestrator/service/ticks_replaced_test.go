package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	runnermodel "iamhero.dev/internal/runner/model"
)

const dayOld = "it is a day old"

// askedToEnd is the session as stored after its end was asked: the reason came with it.
func askedToEnd(s *ticker, why string) {
	s.live.FinishWhy, s.live.Finishing, s.live.Idle = why, true, false
}

func TestReplaced_TheAnswerOfTheFinishIsLost(t *testing.T) {
	s, first := waitingSession(t)
	s.skip += runnermodel.OrchestratorSession
	s.finishErr = errors.New("the reply is lost")
	s.handOver("DEMO-2")
	s.skip += tickLater
	_, _ = s.svc.Wake(s.ctx, s.project, nil)
	require.Len(t, s.finished, 1)
	require.Empty(t, s.wrote.replaced, "the answer never came")

	askedToEnd(s, dayOld)
	s.wake()
	assert.Equal(t, []string{first.RunID.Hex() + " " + dayOld}, s.wrote.replaced)
}

func TestReplaced_TheStoreOfTheReasonFails(t *testing.T) {
	s, first := waitingSession(t)
	askedToEnd(s, dayOld)
	s.replaceErr = errors.New("the database is away")
	_, err := s.svc.Wake(s.ctx, s.project, nil)
	require.ErrorIs(t, err, s.replaceErr, "so that it is tried again")
	_, _, err = s.svc.RunEnded(s.ctx, s.session())
	require.ErrorIs(t, err, s.replaceErr, "the run is not ended without it")

	s.replaceErr = nil
	s.wake()
	assert.Equal(t, []string{first.RunID.Hex() + " " + dayOld}, s.wrote.replaced)
}

func TestReplaced_AtTheEndOfTheRun(t *testing.T) {
	for name, why := range map[string]string{"asked to end": dayOld, "a run without a stored reason": ""} {
		t.Run(name, func(t *testing.T) {
			s, first := waitingSession(t)
			askedToEnd(s, why)
			s.sessionEnds(true)
			if why == "" {
				assert.Empty(t, s.wrote.replaced)
				return
			}
			assert.Equal(t, []string{first.RunID.Hex() + " " + why}, s.wrote.replaced)
		})
	}
}
