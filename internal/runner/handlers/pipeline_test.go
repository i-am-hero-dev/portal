package handlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const helloAutoV1 = `{"version":"v0.2.0","maxRuns":2,"minFreeGB":20,"freeGB":120,"doctor":[],"modes":["test","auto"],"pipelines":["auto@v1"]}`

// S1: a machine that announces only auto@v1 does not get a run asking for
// review@v1, and the run line says why it waits.
func TestPipeline_MachineWithoutItGetsNoRun(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloAutoV1, tok))
	task := tasks.add("HERO-1")
	now := time.Now()
	require.NoError(t, lastRuns.Create(context.Background(), &model.Run{
		TenantID: "alice", TaskID: task.ID, TaskKey: task.Key, Mode: model.ModeAuto, Pipeline: "review@v1",
		State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}))

	code, _ := e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code, "auto@v1 only: no review@v1 run")
	_, line := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, line, "waits: no runner has review@v1; update one")
}

// S2: a runner that lists no pipelines (an older binary) still takes an
// auto run, which is auto@v1, and the lease names that pipeline.
func TestPipeline_OldRunnerTakesAutoV1(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	task := tasks.add("HERO-1")
	queueAuto(t, task) // made before pipelines existed: no pipeline field

	code, run := e.lease(t, tok)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, model.DefaultPipeline, run.Pipeline)
}

// S3: an auto run records the pipeline it is made for.
func TestPipeline_AutoRunRecordsItsPipeline(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloAutoV1, tok))
	task := tasks.add("HERO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "acme/portal"})
	_, err := lastService.StartOn(ctxFor("alice"), task.ID.Hex(), model.ModeAuto, nil, "", model.DangerChoice{})
	require.NoError(t, err)
	runs, err := lastRuns.ListByTask(ctxFor("alice"), task.ID, 1)
	require.NoError(t, err)
	require.Equal(t, "auto@v1", runs[0].Pipeline)

	// A hello with a malformed pipeline name is refused.
	code, _ := e.do(t, jsonReq("/api/runner/v1/hello", `{"version":"v","maxRuns":1,"minFreeGB":1,"doctor":[],"pipelines":["Auto v1"]}`, tok))
	require.NotEqual(t, http.StatusOK, code)
}

// The owner's pipeline: tag picks the run's pipeline; the same tag set by
// an agent is refused, so an agent cannot choose how its work is checked.
func TestPipeline_OwnerTagPicksIt(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", `{"version":"v","maxRuns":2,"minFreeGB":20,"freeGB":120,"doctor":[],"modes":["test","auto"],"pipelines":["auto@v1","review@v1"]}`, tok))
	task := tasks.add("HERO-1")
	task.Tags = append(task.Tags, taskmodel.TagPair{Key: "repo", Value: "acme/portal"}, taskmodel.TagPair{Key: "pipeline", Value: "review@v1"})
	task.TagHistory = []taskmodel.TagChange{{Key: "pipeline", Value: "review@v1", By: "Claude", At: time.Now()}}
	_, err := lastService.StartOn(ctxFor("alice"), task.ID.Hex(), model.ModeAuto, nil, "", model.DangerChoice{})
	require.ErrorContains(t, err, "tag it yourself")

	task.TagHistory = []taskmodel.TagChange{{Key: "pipeline", Value: "review@v1", By: "you", At: time.Now()}}
	_, err = lastService.StartOn(ctxFor("alice"), task.ID.Hex(), model.ModeAuto, nil, "", model.DangerChoice{})
	require.NoError(t, err)
	runs, err := lastRuns.ListByTask(ctxFor("alice"), task.ID, 1)
	require.NoError(t, err)
	require.Equal(t, "review@v1", runs[0].Pipeline)
	code, run := e.lease(t, tok)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "review@v1", run.Pipeline)
}
