package proto

import "iamhero.dev/internal/runner/model"

// ReviewJob is the commit a review run (model.ReviewPipeline) reads.
type ReviewJob = model.ReviewJob

// PathReviewFmt: POST a RunReview → the hub stores it on the run's task as
// a review comment; verdict back moves a task in review to todo (check@v1).
const PathReviewFmt = "/api/runner/v1/runs/%s/review"

// PathQAResultFmt takes the result of a QA run (epicqa/model.Result).
const PathQAResultFmt = "/api/runner/v1/runs/%s/epic-qa"

// RunReview is the runner's independent review of a check@v1 run.
type RunReview struct {
	Verdict    string           `json:"verdict"` // ok or back
	Summary    string           `json:"summary"`
	Points     []RunReviewPoint `json:"points,omitempty"`
	Checked    []string         `json:"checked,omitempty"`
	NotChecked []string         `json:"notChecked,omitempty"`
	// Rated: this runner asks its reviewer for the likelihood of every finding, so the
	// hub refuses one without it. A runner from before the field leaves it out, and its
	// verdicts keep the rule from before.
	Rated bool `json:"rated,omitempty"`
}

// RunReviewPoint is one finding: severity blocker, should or nit; likelihood and harm
// are those of taskmodel.ReviewPoint.
type RunReviewPoint struct {
	Severity   string `json:"severity"`
	Where      string `json:"where,omitempty"`
	What       string `json:"what"`
	Likelihood string `json:"likelihood,omitempty"`
	CoveredBy  string `json:"covered_by,omitempty"`
	Harm       string `json:"harm,omitempty"`
}

// PathPastPointsFmt: POST the files that a hosted review reads → what earlier reviews of
// other tasks found on them. An older hub answers 404.
const PathPastPointsFmt = "/api/runner/v1/runs/%s/past-points"

// MaxPastFiles is how many files a runner names, and the hub looks at.
const MaxPastFiles = 500

// PastPointsRequest names the files from the root of the repo.
type PastPointsRequest struct {
	Repo  string   `json:"repo"` // owner/name of the commit under review
	Files []string `json:"files"`
}

// PastPointsReply has one line for each finding, the newest first. It is empty also when
// this task gets no list, see model.PastPoints: Found is how many there are all the same.
type PastPointsReply struct {
	Points []string `json:"points,omitempty"`
	Found  int      `json:"found"`
}

// PastAnswer is what a runner got for its question. Failed: no answer came.
type PastAnswer struct {
	PastPointsReply
	Failed bool
}

// Counts are the numbers of the start whose prompt has the answer.
func (a *PastAnswer) Counts() *model.PastPoints {
	return &model.PastPoints{Found: a.Found, Given: len(a.Points), Failed: a.Failed}
}
