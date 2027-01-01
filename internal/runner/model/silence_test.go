package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSilent(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	const long = 30 * time.Minute
	first := func(r *Run) { r.Orchestrator.Tick.ID, r.Orchestrator.Tick.TakenAt = r.ID, nil }
	for name, c := range map[string]struct {
		change func(r *Run)
		want   bool
	}{
		"nothing since it began":         {func(*Run) {}, true},
		"one second is left":             {func(r *Run) { r.Orchestrator.Tick.TakenAt = ago(OrchestratorSilence - time.Second) }, false},
		"exactly ten minutes":            {func(r *Run) { r.Orchestrator.Tick.TakenAt = ago(OrchestratorSilence) }, true},
		"it did something lately":        {func(r *Run) { r.Hosted.ActedAt = ago(9 * time.Minute) }, false},
		"that was too long ago":          {func(r *Run) { r.Hosted.ActedAt = ago(OrchestratorSilence) }, true},
		"what an earlier turn did":       {func(r *Run) { r.Hosted.ActedAt = ago(time.Hour) }, true},
		"heartbeats go on":               {func(r *Run) { r.LastBeatAt = ago(0) }, true},
		"the first turn, not delivered":  {first, false},
		"the first turn, receipt lost":   {func(r *Run) { first(r); r.Hosted.ActedAt = ago(OrchestratorSilence) }, true},
		"the first turn, given up":       {func(r *Run) { first(r); r.Orchestrator.Tick.LostAt = ago(OrchestratorSilence) }, true},
		"given up a short while ago":     {func(r *Run) { first(r); r.Orchestrator.Tick.LostAt = ago(9 * time.Minute) }, false},
		"the first turn, delivered":      {func(r *Run) { first(r); r.Orchestrator.Tick.TakenAt = ago(OrchestratorSilence) }, true},
		"the first turn, being prepared": {func(r *Run) { first(r); r.State = RunPreparing }, false},
		"started lately after long prep": {func(r *Run) { first(r); r.RunningAt = ago(9 * time.Minute) }, false},
		"started, not delivered":         {func(r *Run) { first(r); r.RunningAt = ago(OrchestratorSilence) }, false},
		"back after its computer was":    {func(r *Run) { r.RunningAt = ago(time.Minute) }, false},
		"preparing again":                {func(r *Run) { r.State = RunPreparing }, false},
		"the first turn, in the queue":   {func(r *Run) { first(r); r.State = RunQueued }, false},
		"a later message is not taken":   {func(r *Run) { r.Orchestrator.Tick.TakenAt = nil }, false},
		"no place on its computer":       {func(r *Run) { r.Orchestrator.Tick.TakenAt, r.Orchestrator.Tick.FullAt = nil, ago(time.Minute) }, false},
		"it waits for the next turn":     {func(r *Run) { r.Orchestrator.Tick.EndedAt = ago(20 * time.Minute) }, false},
		"asked to end":                   {func(r *Run) { r.Orchestrator.FinishAt = ago(long) }, false},
		"a turn of an older version":     {func(r *Run) { r.Orchestrator.Tick.Watched = false }, false},
		"a run without turns":            {func(r *Run) { r.Orchestrator.Tick = nil }, false},
		"at a usage limit":               {func(r *Run) { r.Limit = &LimitWait{At: *ago(long)} }, false},
		"a usage limit ended lately":     {func(r *Run) { r.Limit = &LimitWait{At: *ago(long), EndedAt: ago(9 * time.Minute)} }, false},
		"a usage limit ended long ago":   {func(r *Run) { r.Limit = &LimitWait{At: *ago(long), EndedAt: ago(OrchestratorSilence)} }, true},
		"its agent has ended":            {func(r *Run) { r.State = RunExited }, false},
		"its computer is away":           {func(r *Run) { r.State = RunOffline }, false},
		"a run that works on a task":     {func(r *Run) { r.Orchestrator = nil }, false},
	} {
		r := &Run{ID: bson.NewObjectID(), State: RunRunning, CreatedAt: now.Add(-long)}
		r.LeasedAt = ago(long)
		r.Orchestrator = &OrchestratorJob{Tick: &Tick{ID: bson.NewObjectID(), At: now.Add(-long), TakenAt: ago(long), Watched: true}}
		c.change(r)
		assert.Equal(t, c.want, r.Silent(now), name)
	}
}

func TestWhyClosed(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	killed, done := -1, 0
	late := "; the runner did not report cleanup within 5 minutes"
	for name, c := range map[string]struct {
		ago   time.Duration
		job   OrchestratorJob
		state string
		code  *int
		want  string
	}{
		"silent":                            {StopIgnoredAfter, OrchestratorJob{TimedOut: true, Silent: true}, RunRunning, nil, OrchestratorSilentNotEnded},
		"it has a second left":              {StopIgnoredAfter - time.Second, OrchestratorJob{TimedOut: true, Silent: true}, RunRunning, nil, ""},
		"an hour":                           {StopIgnoredAfter, OrchestratorJob{TimedOut: true}, RunPreparing, nil, OrchestratorNotEnded},
		"a person":                          {StopIgnoredAfter, OrchestratorJob{}, RunRunning, nil, OrchestratorStopIgnored},
		"a person, after the silence":       {StopIgnoredAfter, OrchestratorJob{Silent: true}, RunRunning, nil, OrchestratorStopIgnored},
		"silent, killed, never cleaned up":  {StopIgnoredAfter, OrchestratorJob{TimedOut: true, Silent: true}, RunExited, &killed, OrchestratorSilent + late},
		"silent, another reason stored":     {StopIgnoredAfter, OrchestratorJob{TimedOut: true, Silent: true}, RunExited, &killed, OrchestratorSilent + "; boom" + late},
		"silent, but it ended well":         {StopIgnoredAfter, OrchestratorJob{TimedOut: true, Silent: true}, RunExited, &done, ""},
		"an hour, killed: the clean-up has": {StopIgnoredAfter, OrchestratorJob{TimedOut: true}, RunExited, &killed, ""},
		"its computer is away":              {StopIgnoredAfter, OrchestratorJob{TimedOut: true, Silent: true}, RunOffline, nil, ""},
	} {
		at := now.Add(-c.ago)
		c.job.OverdueAt = &at
		r := &Run{State: c.state, ExitCode: c.code}
		if name == "silent, another reason stored" {
			r.Reason = "boom"
		}
		r.Orchestrator = &c.job
		assert.Equal(t, c.want, r.WhyClosed(now), name)
	}
	assert.Empty(t, (&Run{State: RunRunning}).WhyClosed(now))
}
