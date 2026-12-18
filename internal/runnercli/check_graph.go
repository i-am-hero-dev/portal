package runnercli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/tggo/claude-agent-go/graph"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// checkPipeline reviews work that is already on the default branch: a
// session committed it and handed the task over, and the owner wants an
// independent look before closing it. There is no agent:
//
//	verify ──► review ──► end
//
// verify runs the repo's checks on the default branch (red or green, the
// review runs anyway and the result says both); the reviewer finds the
// task's commits in its progress reports and reads them with git show.
// Nothing is pushed and the task's status is left alone: the findings go
// to the task as review.md.
const checkPipeline = "check@v1"

func init() { pipelines[checkPipeline] = pipelineFunc(runCheckV1) }

func runCheckV1(ctx context.Context, st autoSteps) (autoState, error) {
	g, err := checkGraph(st)
	if err != nil {
		return autoState{}, err
	}
	s, _, err := g.Run(ctx, autoState{})
	return s, err
}

// checkGraph builds check@v1. One review round only: there is no agent to
// send findings back to.
func checkGraph(st autoSteps) (*graph.Runnable[autoState], error) {
	g := graph.New[autoState]("check-run").
		AddAgentNode("review", func(ctx context.Context, s *autoState) error {
			if st.review == nil {
				return nil
			}
			s.Reviews++
			res, err := st.review(ctx, s.Reviews)
			if err != nil {
				return err
			}
			s.Open = res.Back
			return nil
		}).
		AddEdge("review", graph.End)
	if !st.hasPlans {
		return g.AddEdge(graph.Start, "review").Compile(graph.WithMaxSteps(4))
	}
	g = g.AddNode("verify", func(ctx context.Context, s *autoState) error {
		res, err := st.verify(ctx)
		if err != nil {
			// A check that could not run (a missing image, a broken
			// recipe) must not cancel the review: the run line says why.
			if ctx.Err() != nil || errors.Is(err, errRunStopped) {
				return err
			}
			s.Why = clip("verify could not run: "+err.Error(), 300)
			return nil
		}
		s.Green = res.Pass
		if !res.Pass {
			s.Why = fmt.Sprintf("verify on the default branch is red: %d error(s)", res.Errors)
		}
		return nil
	}).
		AddEdge(graph.Start, "verify").
		AddEdge("verify", "review")
	return g.Compile(graph.WithMaxSteps(4))
}

// isCheck reports whether the run only reviews committed work.
func isCheck(name string) bool { return name == checkPipeline }

// checkDiff is what the reviewer of a check run reads instead of a branch
// diff: where to find the work.
func checkDiff(taskKey string, repos []string) []byte {
	return []byte("No branch diff: this run reviews work already on the default branch.\n" +
		"Find the commits in the task's progress reports: get_task {\"task_key\":\"" + taskKey + "\",\"comments\":true,\"comments_limit\":100}.\n" +
		"Read each with `git show <sha>` in its repository; a sha that is not in the repository is itself a finding.\n" +
		"Repositories: " + strings.Join(repos, ", ") + "\n")
}

// checkRunning reports a check run as running (an auto run does it on the
// agent's first start); false when the hub already ended it.
func (a *autoRun) checkRunning() bool {
	a.stopPrep()
	if _, err := a.report(model.RunRunning, nil); err != nil {
		if errors.Is(err, ErrRunGone) {
			a.log.Warn("run ended while it started", zap.Error(err))
			return false
		}
		a.log.Warn("report running", zap.Error(err))
	}
	return true
}
