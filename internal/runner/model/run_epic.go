package model

import "time"

// CodexReviews is what a runner lists among its pipelines when its hosted Codex
// sessions can review an epic: they reach iamhero and read the repos. The run
// itself is a CodexPipeline one; nobody picks this name for a task.
const CodexReviews = "codex-review@v1"

// EpicLane is the lane of the run that reviews an epic: it runs next to a
// session that still works on the epic.
const EpicLane = "epic-review"

// EpicReviewWait is how long such a run waits for its machine, which may sleep.
const EpicReviewWait = 12 * time.Hour

// OnlyByHub reports whether nobody can pick the pipeline: iamhero starts it.
func OnlyByHub(pipeline string) bool {
	return pipeline == ReviewPipeline || pipeline == CodexReviews || pipeline == CodexCommits || pipeline == CodexBriefs || pipeline == ClaudeCommits || pipeline == CodexDecisions || pipeline == CodexReadings || pipeline == ReportReviews || pipeline == ClaudeReports || pipeline == QAPipeline || pipeline == RepairPipeline
}

// ReviewsEpic reports whether the run only gives verdicts: on the subtasks of its
// task, or, with a CommitReview, on the task itself. One that walks its epic for QA does too.
func (r *Run) ReviewsEpic() bool { return len(r.ReviewTasks) > 0 || r.QA != nil }
