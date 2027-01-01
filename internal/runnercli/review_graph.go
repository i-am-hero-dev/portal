package runnercli

import (
	"context"

	"github.com/i-am-hero-dev/agents/flow/graph"
)

// reviewPipeline is the second pipeline: auto@v1 plus an independent review
// after a green verify (owner's answers on the pipeline's task, 2026-12-12):
//
//	agent ──► verify ──[green]──► review ──[no blocking/should-fix]──► end
//	  ▲          │                  │
//	  ├──[red]───┘                  │
//	  └──[findings, rounds left]────┘
//	                                └──[findings, last round]──► end (open findings in the report)
//
// The reviewer is a fresh session that reads only the task, its scenarios
// and the diff; it may read and run the checks but not edit. Blocking and
// should-fix findings go back to the agent (its own session), nits only into
// the report. At most maxReviewRounds rounds.
const reviewPipeline = "review@v1"

// maxReviewRounds bounds the review loop.
const maxReviewRounds = 2

func init() { pipelines[reviewPipeline] = pipelineFunc(runReviewV1) }

func runReviewV1(ctx context.Context, st autoSteps) (autoState, error) {
	g, err := reviewGraph(st)
	if err != nil {
		return autoState{}, err
	}
	s, _, err := g.Run(ctx, autoState{})
	return s, err
}

// reviewGraph builds review@v1 from the same agent and verify nodes as
// auto@v1, plus the review node.
func reviewGraph(st autoSteps) (*graph.Runnable[autoState], error) {
	g := graph.New[autoState]("review-run").
		AddAgentNode("agent", agentNode(st)).
		AddNode("verify", verifyNode(st)).
		AddAgentNode("review", reviewNode(st)).
		AddEdge(graph.Start, "agent").
		AddConditionalEdge("agent", func(s *autoState) string {
			switch {
			case s.Exit != 0:
				return graph.End
			case !st.hasPlans:
				return "review" // nothing to verify: straight to the review
			default:
				return "verify"
			}
		}, "verify", "review", graph.End).
		AddConditionalEdge("verify", func(s *autoState) string {
			switch {
			case s.Why != "":
				return graph.End
			case s.Green:
				return "review"
			default:
				return "agent"
			}
		}, "agent", "review", graph.End).
		AddConditionalEdge("review", func(s *autoState) string {
			if s.Feedback != "" {
				return "agent"
			}
			return graph.End
		}, "agent", graph.End)
	// Every review round can add an agent try and a verify on top of the
	// verify loop of auto@v1.
	return g.Compile(graph.WithMaxSteps(2*st.maxTries + 4 + 3*maxReviewRounds))
}

// reviewNode runs one review round. Findings that must be fixed go back to
// the agent while rounds are left; after the last round they stay open and
// the run hands over with them listed.
func reviewNode(st autoSteps) func(ctx context.Context, s *autoState) error {
	return func(ctx context.Context, s *autoState) error {
		if st.review == nil {
			return nil
		}
		s.Reviews++
		res, err := st.review(ctx, s.Reviews)
		if err != nil {
			return err
		}
		s.Open = res.Back
		if len(res.Back) == 0 || s.Reviews >= maxReviewRounds {
			return nil
		}
		// A fresh verify history for the fix: the error counts before the
		// review say nothing about whether the fix is converging.
		s.Errs, s.Green = nil, false
		s.Feedback, s.FromReview = reviewFeedback(res.Back), true
		return nil
	}
}
