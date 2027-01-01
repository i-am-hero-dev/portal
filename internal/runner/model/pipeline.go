package model

import (
	"regexp"
	"slices"
)

// DefaultPipeline is the pipeline of an auto run that names none: every
// auto run before pipelines existed, and every runner that does not list
// its pipelines (older binaries) can run exactly this one.
const DefaultPipeline = "auto@v1"

// PipelineRe is the shape of a pipeline name: name@vN.
var PipelineRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}@v[0-9]{1,4}$`)

// HasPipeline reports whether the machine can run pipeline p. A runner
// that lists none is an older binary and has only DefaultPipeline.
func (r *Runner) HasPipeline(p string) bool {
	if len(r.Status.Pipelines) == 0 {
		return p == DefaultPipeline
	}
	return slices.Contains(r.Status.Pipelines, p)
}

// RunnerPipelines is what a runner can run, for the lease filter.
func RunnerPipelines(r *Runner) []string {
	if len(r.Status.Pipelines) == 0 {
		return []string{DefaultPipeline}
	}
	return r.Status.Pipelines
}

// PipelineOf is the pipeline run r uses: its own, or DefaultPipeline for an
// auto run that names none; "" for test and hands-on runs, which have no
// pipeline.
func PipelineOf(r *Run) string {
	if r.Mode != ModeAuto {
		return ""
	}
	if r.Pipeline == "" {
		return DefaultPipeline
	}
	return r.Pipeline
}

// CodexWork are the pipeline of Codex sessions and what a runner says it can do with them.
var CodexWork = []string{CodexPipeline, CodexReviews, CodexCommits, CodexBriefs, CodexDecisions, CodexReadings, ReportReviews}

// LeaseFilter is the modes and pipelines a request of runner r may be answered
// with. codexOnly narrows them to Codex sessions; can is false when r has none.
func LeaseFilter(r *Runner, codexOnly bool) (modes, pipelines []string, can bool) {
	modes, pipelines = r.Status.Modes, RunnerPipelines(r)
	if !codexOnly {
		return modes, pipelines, true
	}
	pipelines = slices.DeleteFunc(slices.Clone(pipelines), func(p string) bool { return !slices.Contains(CodexWork, p) })
	can = slices.Contains(pipelines, CodexPipeline) && (len(modes) == 0 || slices.Contains(modes, ModeAuto))
	return []string{ModeAuto}, pipelines, can
}
