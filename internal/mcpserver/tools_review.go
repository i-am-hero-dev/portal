// Package mcpserver — tools_review.go: review_task, the structured way for
// any agent to review work handed over (HERO-225), and the reviews get_task
// returns. A task can have many reviews (several reviewers, rounds after
// fixes); all of them stay, newest first.
package mcpserver

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// ReviewIn is the review_task input.
type ReviewIn struct {
	TaskKey    string           `json:"task_key" jsonschema:"task key such as HERO-12"`
	ReviewID   string           `json:"review_id,omitempty" jsonschema:"the id start_review gave for this review, or the one in the message that asked your session for it; required while a review of the task is in progress. A verdict of a review that ended or was replaced is saved and changes nothing. A run that reviews an epic was given none and needs none. An ok with an id that is no review of the task is refused"`
	SHA        string           `json:"sha,omitempty" jsonschema:"the commit you read, 40 digits: what git rev-parse HEAD prints in the folder where you read it, not a copy of what you were asked for. Another commit than the review asks for is refused and nothing is stored. A hosted review of a commit must have it. Leave it out when your review is of no commit"`
	SessionID  string           `json:"session_id,omitempty" jsonschema:"your own session id. Needed from a client that does not name its session itself (Codex: codex- and $CODEX_THREAD_ID; Pi: pi- and the session id): without it an ok does not count for release_candidate. Claude Code can leave it out"`
	Verdict    string           `json:"verdict" jsonschema:"ok (accepted: no longer holds the merge of its pull request, which still waits for the checks and the merge policy; only a task without an open one may then be set to done) or back (more work: the task goes back to in_progress)"`
	Summary    string           `json:"summary" jsonschema:"one sentence verdict, max 300 characters"`
	Points     []ReviewPointIn  `json:"points,omitempty" jsonschema:"findings; back needs a blocker or a should, nits alone go with ok. From the second review of a task on, back needs a blocker"`
	FollowUps  []ReviewPointIn  `json:"follow_ups,omitempty" jsonschema:"in any review: a sometimes or theoretical finding without a harm and without a Regression: label (one with either is a point in every review, never here); in a review after a back: new findings that are no blocker and lie outside the last fix; in any review: findings that a decision of the task, which two models agreed on, moves elsewhere. From the second review of a task on also every finding that is no blocker, the unfixed ones too; from then on one with a harm or a Regression: label is a blocker at any likelihood and goes in points. In a review of a task with collects_findings they stay in the review: put the steps that reproduce each into its what, within 500 characters. They do not send the task back, also next to an ok: nits stay in the review, iamhero collects only the other findings in a low task, create none yourself"`
	WaitsFor   *WaitsForIO      `json:"waits_for,omitempty" jsonschema:"only with back, and only when nothing can be done on any point before a deploy or the end of a measurement on production: the task is on hold until then, and goes to in_progress after it"`
	Answers    []ReviewAnswerIO `json:"scenario_answers,omitempty" jsonschema:"your answers to @manual scenarios of the task that you checked by reading (git history, logs, numbers). With an ok that counts they stand as if they were reported, so the task can close. Leave out one that needs a person (a sign-in, a look on a phone) and say so in not_checked"`
	Checked    []string         `json:"checked,omitempty" jsonschema:"what you checked and how: prod, browser widths and themes, tests, code"`
	NotChecked []string         `json:"not_checked,omitempty" jsonschema:"what you could not or did not check"`
	Code       string           `json:"verdict_code,omitempty" jsonschema:"only for a reviewer that iamhero started: the code in the message that asked it for the verdict. Everybody else leaves it out"`
}

// ReviewView is one review as get_task returns it.
type ReviewView struct {
	Destinations []findingDestination `json:"destinations,omitempty"`
	CommentID    string               `json:"comment_id"`
	By           string               `json:"by"`
	ByType       string               `json:"by_type"`
	At           string               `json:"at"`
	Verdict      string               `json:"verdict"`
	Summary      string               `json:"summary"`
	Points       []ReviewPointIO      `json:"points,omitempty"`
	// FollowUps did not send the task back: only non-nits go to FollowUpTask.
	FollowUps    []ReviewPointIO       `json:"follow_ups,omitempty"`
	FollowUpTask string                `json:"follow_up_task,omitempty"`
	WaitsFor     *taskmodel.HeldReason `json:"waits_for,omitempty"`
	Answers      []ReviewAnswerIO      `json:"scenario_answers,omitempty"`
	Checked      []string              `json:"checked,omitempty"`
	NotChecked   []string              `json:"not_checked,omitempty"`
	SHA          string                `json:"sha,omitempty"`          // the commit start_review named
	CommitOnly   bool                  `json:"commit_only,omitempty"`  // it is about that commit of the main branch and says nothing about the task
	Again        string                `json:"again_reason,omitempty"` // why the commit was reviewed once more after a verdict
	// ReviewerUnknown: iamhero does not know which session gave it; such an ok does not
	// count for release_candidate.
	ReviewerUnknown bool `json:"reviewer_unknown,omitempty"`
	// CostUSD is what the hosted session of the review cost, once its price is known.
	// CostPartial: some of it has no price, so it cost at least that.
	CostUSD     float64 `json:"cost_usd,omitempty"`
	CostPartial bool    `json:"cost_partial,omitempty"`
	session     string  // of the reviewer
}

// maxReviews is how many reviews get_task returns (newest first).
const maxReviews = 20

func (s *Server) registerReviewTools() {
	addTool(s.mcp, &mcp.Tool{
		Name: "review_task",
		Description: "Post a review of work handed over for review: verdict ok or back, a one-line summary, findings " +
			"(severity blocker / should / nit, where, what, fix) and what you checked or did not. " +
			"A task keeps every review; get_task returns them under \"reviews\", newest first. " +
			"back also moves the task to in_progress so it gets fixed, a closed one too when its review was started after it was closed; with waits_for it is on hold until a deploy or the end of a measurement; ok changes no status by itself, but puts the task back in review when it replaces a back on the same commit. " +
			"With an open pull request a back holds the merge. An ok is not yet a merge: that also waits for green checks and for the merge policy (owner_merges in .iamhero/pull-requests.yaml, the project's auto-merge, the tier), which can leave it to a session or the owner. Do not set such a task to done: iamhero closes it when the merge is on production, and only when nothing else holds it (an unanswered question to the owner, an open subtask or dependency, a review that holds the close, a tier that a person closes). " +
			"An ok of the session that did the work (claimed the task or handed it over) is refused. " +
			"Codex and Pi pass their own session_id, or the ok does not count for a release. " +
			"See guide topic review.",
	}, s.reviewTask)
}

func (s *Server) reviewTask(ctx context.Context, _ *mcp.CallToolRequest, in ReviewIn) (*mcp.CallToolResult, CommentOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeReviewsWrite); err != nil {
		return nil, CommentOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, CommentOut{}, err
	}
	if in.ReviewID, err = s.reviewAnswered(ctx, t, in.ReviewID); err != nil {
		return nil, CommentOut{}, err
	}
	searched, err := s.searchIsOver(ctx, &in)
	if err != nil {
		return nil, CommentOut{}, err
	}
	r := &taskmodel.Review{Verdict: in.Verdict, Summary: in.Summary, Checked: in.Checked, NotChecked: in.NotChecked}
	if r.Points, err = pointsOf(in.Points, "point", t, searched); err != nil {
		return nil, CommentOut{}, err
	}
	if r.FollowUps, err = pointsOf(in.FollowUps, "follow_up", t, searched); err != nil {
		return nil, CommentOut{}, err
	}
	if r.WaitsFor, err = in.WaitsFor.reason(); err != nil {
		return nil, CommentOut{}, err
	}
	if err = r.RequireLikelihood(); err != nil {
		return nil, CommentOut{}, errx.Validation(err.Error())
	}
	if err = s.insideChange(ctx, r); err != nil {
		return nil, CommentOut{}, err
	}
	if r.Answers, err = reviewAnswers(ctx, t, in.Answers); err != nil {
		return nil, CommentOut{}, err
	}
	key := actor.FromContext(ctx, tenant.Get(ctx)).ID
	ctx, unknown, err := s.asReviewer(ctx, in.SessionID)
	if err != nil {
		return nil, CommentOut{}, err
	}
	asked, err := s.askedReview(ctx, t, in.ReviewID)
	if err != nil {
		return nil, CommentOut{}, err
	}
	sha := reviewedSHA(t, asked, in.ReviewID)
	held := asked == nil && t.ReviewHold != nil && t.ReviewHold.ID.Hex() == strings.TrimSpace(in.ReviewID)
	if err = s.markReport(ctx, t, r, in.ReviewID, in.SHA, held); err != nil {
		return nil, CommentOut{}, err
	}
	if err = s.markReport(ctx, t, r, in.ReviewID, in.SHA, held); err != nil {
		return nil, CommentOut{}, err
	}
	if held {
		ctx = taskmodel.WithReviewFiling(ctx, t.ReviewHold.ID)
	}
	r.Submission = submission(&in)
	call := &reviewCall{t: t, r: r, asked: asked, in: &in, sha: sha, held: held, key: key, unknown: unknown}
	if err = reaction.InTurn(ctx, s.cfg.ReviewTurns, t.ID, func(ctx context.Context) error { return s.judgeAndStore(ctx, call) }); err != nil {
		return nil, CommentOut{}, err
	}
	if out := call.answered; out != nil {
		if out.FollowUpTask != "" {
			out.Note = joinNotes(out.Note, s.addScenarios(ctx, out.FollowUpTask, testsToFile(r.FollowUps)))
		}
		return nil, *out, nil
	}
	c, stands, unknown := call.stored, call.stands, call.unknown
	out := CommentOut{Destinations: destinations(r), CommentID: c.ID.Hex(), Status: t.Status, FollowUpTask: r.FollowUpTask}
	counts, note := s.endReviewRound(ctx, t, in.ReviewID, c)
	out.Note = joinNotes(note, stands)
	if c.Review != nil && c.Review.Verdict == taskmodel.ReviewOK && c.Review.ReviewerUnknown {
		out.Note = joinNotes(note, stands, "review saved, but this ok does not count for release_candidate: "+unknown+". To give one that counts, start_review the commit again")
	}
	if r.FollowUpTask != "" {
		out.Note = joinNotes(out.Note, s.addScenarios(ctx, r.FollowUpTask, testsToFile(r.FollowUps)))
	}
	if !counts || r.Late {
		return nil, out, nil
	}
	// Before the task goes back: its next session reads them with the points. Nobody
	// fixes a point of an ok here, or works on a task that stays closed.
	if r.Verdict == taskmodel.ReviewBack && (!taskmodel.IsClosed(t.Status) || backReopens(t, in.ReviewID)) {
		out.Note = joinNotes(out.Note, s.addScenarios(ctx, t.Key, testsOf(r.Points)))
	}
	answers := s.keepAnswers(ctx, t, r, c.ID, sha)
	out.Note = strings.TrimPrefix(out.Note+answers, "; ")
	s.tellReactions(ctx, t, sha)
	out.Status, out.Note = s.closeReported(ctx, t, r, out.Status, out.Note, answers == "")
	if later := s.judgeAgain(ctx, t); later != "" {
		out.Note = strings.TrimPrefix(out.Note+"; "+later, "; ")
	}
	if left, _ := t.WorkMove(); r.Verdict == taskmodel.ReviewOK && left == taskmodel.StatusInProgress {
		status, said := s.restoreReview(ctx, t)
		out.Status, out.Note = status, strings.TrimPrefix(out.Note+"; "+said, "; ")
		out.Note = strings.TrimSuffix(out.Note, "; ")
	}
	if r.Verdict == taskmodel.ReviewBack && backReopens(t, in.ReviewID) {
		before := out.Note
		out.Status, out.Note = s.backToWork(ctx, t, sha)
		if r.WaitsFor != nil && out.Status != taskmodel.StatusHold {
			out.Note += cmp.Or(s.notHeld(ctx, t, r.WaitsFor), ", not on hold")
		}
		if before != "" {
			out.Note += "; " + before
		}
	}
	return nil, out, nil
}

// backReopens: a back sends a task in review to work again. A closed one only when
// its review was started after it was closed, to read a commit that holds the
// release: closing a task while somebody reads it stays the last word.
func backReopens(t *taskmodel.Task, reviewID string) bool {
	if !taskmodel.IsClosed(t.Status) {
		return t.WorkStatus() == taskmodel.StatusReview
	}
	return reviewID != "" && t.ReviewHold != nil && t.ReviewHold.StartedAt.After(t.ClosedSince())
}

func reviewView(id, by, byType string, at time.Time, r *taskmodel.Review) ReviewView {
	v := ReviewView{
		CommentID: id, By: by, ByType: byType, At: at.UTC().Format(time.RFC3339),
		Destinations: destinations(r), Verdict: r.Verdict, Summary: r.Summary, WaitsFor: r.WaitsFor, Checked: r.Checked, NotChecked: r.NotChecked, SHA: cmp.Or(r.SHA, r.About), CommitOnly: r.About != "", Again: r.Again, ReviewerUnknown: r.ReviewerUnknown, FollowUpTask: r.FollowUpTask,
		Answers: reviewAnswerViews(r.Answers),
	}
	for _, p := range r.Points {
		v.Points = append(v.Points, ReviewPointIO(p))
	}
	for _, p := range r.FollowUps {
		p.ScenarioID = "" // of this task, but another one fixes it: it has the text
		v.FollowUps = append(v.FollowUps, ReviewPointIO(p))
	}
	return v
}
