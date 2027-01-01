package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	msgmocks "iamhero.dev/internal/agentmsg/mocks"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/errx"
)

// Three letters of the largest size are three runs: the fourth is refused.
func TestSendToOrchestrator_ABacklogIsRefused(t *testing.T) {
	long := strings.Repeat("a", orchestrator.MaxLetter-10)
	for unread, refused := range map[int]bool{0: false, 2: false, 3: true, 8: true} {
		set, woke := &model.Settings{ProjectID: bson.NewObjectID(), OwnerID: "alice", On: true, OnAt: time.Now().Add(-time.Hour)}, 0
		var waiting []model.Event
		for n := range unread {
			waiting = append(waiting, message(n, time.Now(), long))
		}
		mail := msgmocks.NewStorage(t)
		if !refused {
			mail.EXPECT().Insert(mock.Anything, mock.Anything).Return(nil)
		}
		_, err := teller(t, set, mail, &woke, waiting...).Tell(as("team", "alice"), &orchestrator.Letter{ProjectID: set.ProjectID, Text: long})
		if !refused {
			require.NoError(t, err, unread)
			continue
		}
		var xe *errx.Error
		require.ErrorAs(t, err, &xe, unread)
		assert.Equal(t, errx.KindRateLimited, xe.Kind(), unread)
		assert.ErrorContains(t, err, "unread messages", unread)
		assert.Zero(t, woke, unread)
	}
}

// The run that leaves a message to the next one was told of the owner's step: once is enough.
func TestWake_AStepIsToldOnceWhenMessagesAreCut(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	long := strings.Repeat("a", orchestrator.MaxLetter-10)
	r := newMailRig(t, now.Add(-time.Minute), long, "second "+long)
	r.set.WokenAt, r.set.WokenBy = now.Add(-30*time.Second), model.EventResumed // after both messages

	r.look(t)
	require.Len(t, r.prompts, 1)
	assert.Contains(t, r.prompts[0], "ended the pause")
	assert.NotContains(t, r.prompts[0], `"text":"second `)

	r.handled = []bson.ObjectID{r.runs[0].RunID}
	r.now = r.now.Add(time.Minute)
	r.look(t)
	require.Len(t, r.prompts, 2)
	assert.Contains(t, r.prompts[1], `"text":"second `)
	assert.NotContains(t, r.prompts[1], "ended the pause")
}

func TestWake_AMessageFromBeforeItWasTurnedOnIsNotRead(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	r := newMailRig(t, now.Add(-2*time.Hour))
	r.set.OnAt = now.Add(-time.Hour)
	before := model.Run{RunID: bson.NewObjectID(), At: now.Add(-time.Minute), Through: now.Add(-time.Minute)}
	r.runs, r.handled = []model.Run{before}, []bson.ObjectID{before.RunID}
	r.look(t)
	r.runs, r.handled = nil, nil // also with no run since
	r.look(t)
	for _, p := range r.prompts {
		assert.NotContains(t, p, "please look")
	}
}

// A read in another order than the storing fills fewer runs than the runs will take: the
// letters are counted in the order of their storing, also those of one millisecond.
func TestSendToOrchestrator_TheBacklogIsCountedInTheStoredOrder(t *testing.T) {
	at := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	small, big := strings.Repeat("a", 750), strings.Repeat("a", 1700)
	for name, times := range map[string][3]time.Time{
		"by time":                       {at, at.Add(time.Second), at.Add(2 * time.Second)},
		"by id in the same millisecond": {at, at, at},
	} {
		set, woke := &model.Settings{ProjectID: bson.NewObjectID(), OwnerID: "alice", On: true, OnAt: at.Add(-time.Hour)}, 0
		first, second, third := message(1, times[0], small), message(2, times[1], big), message(3, times[2], small)
		s := teller(t, set, msgmocks.NewStorage(t), &woke, first, third, second)
		_, err := s.Tell(as("team", "alice"), &orchestrator.Letter{ProjectID: set.ProjectID, Text: big})
		assert.ErrorContains(t, err, "unread messages", name)
	}
}
