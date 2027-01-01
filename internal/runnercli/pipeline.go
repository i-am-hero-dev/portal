package runnercli

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"iamhero.dev/internal/runner/proto"
)

// A pipeline is the shape of an auto run: which steps run in which order
// and when the run stops. Pipelines are Go code, named and versioned
// ("auto@v1"), so a new shape (say, with an independent review step) can
// sit next to the old one and a run says which one it used. Only the
// pipelines import claude-agent-go's graph; the run plumbing (starting the
// agent, verify, reporting to the hub) reaches them as autoSteps.
type pipeline interface {
	// Run drives the steps and returns the final state: the last agent's
	// exit code and, when verify stayed red, why the run stopped.
	Run(ctx context.Context, st autoSteps) (autoState, error)
}

// pipelineFunc lets a plain function be a pipeline.
type pipelineFunc func(ctx context.Context, st autoSteps) (autoState, error)

// Run calls f.
func (f pipelineFunc) Run(ctx context.Context, st autoSteps) (autoState, error) { return f(ctx, st) }

// autoPipeline is the pipeline every auto run uses today; the hub's
// model.DefaultPipeline names the same one.
const autoPipeline = "auto@v1"

// pipelines is the registry, keyed by name@version. It is filled at build
// time only, so reads need no lock.
var pipelines = map[string]pipeline{
	autoPipeline: pipelineFunc(runAutoV1),
}

// errUnknownPipeline: a name that is not registered. There is no fallback
// to a default: a run that asked for a pipeline this runner does not have
// must not silently run another one.
var errUnknownPipeline = errors.New("unknown pipeline")

// lookupPipeline returns the pipeline registered under name.
func lookupPipeline(name string) (pipeline, error) {
	p, ok := pipelines[name]
	if !ok {
		return nil, fmt.Errorf("%w %q (this runner has %v)", errUnknownPipeline, name, pipelineNames())
	}
	return p, nil
}

// runPipeline is the pipeline the hub asked for; an older hub sends none,
// which means auto@v1.
func runPipeline(r *proto.Run) string {
	if r.Pipeline == "" {
		return autoPipeline
	}
	return r.Pipeline
}

// pipelineNames lists the registered pipelines, sorted.
func pipelineNames() []string {
	out := make([]string, 0, len(pipelines))
	for n := range pipelines {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// runAutoV1 is today's agent → verify → retry graph (autoGraph).
func runAutoV1(ctx context.Context, st autoSteps) (autoState, error) {
	g, err := autoGraph(st)
	if err != nil {
		return autoState{}, err
	}
	s, _, err := g.Run(ctx, autoState{})
	return s, err
}
