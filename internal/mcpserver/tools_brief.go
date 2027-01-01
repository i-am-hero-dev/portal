// Package mcpserver — tools_brief.go: get_task with view "brief", what an agent
// that takes the task has to read: only what still holds, and not the history.
package mcpserver

import (
	"context"
	"regexp"
	"slices"

	"iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

const viewBrief = "brief"

// How many characters of each part the brief view gives at most.
const (
	briefDescription = 12000
	briefScenarios   = 8000
	briefQuestions   = 4000
	briefReview      = 8000
	briefDecisions   = 6000
	briefSpecReview  = 6000
	// maxBriefDecisions is how many decisions it gives, each on a topic of its own.
	maxBriefDecisions = 3
)

// BriefView is what the brief view adds to the task.
type BriefView struct {
	// Review is the newest verdict that counts, with its points alone.
	Review *BriefReview `json:"review,omitempty"`
	// Decisions are the last settled one of each topic, the newest first.
	Decisions  []BriefDecision `json:"decisions,omitempty"`
	SpecReview *CommentView    `json:"spec_review,omitempty"`
	LeftOut    BriefLeftOut    `json:"left_out"`
}

// BriefDecision is what was decided last on one topic.
type BriefDecision struct {
	// Comments, the oldest first: the last one agrees, or is a person's word.
	Comments []CommentView `json:"comments"`
	// Replaces are the comment ids of the earlier decisions on it.
	Replaces []string `json:"replaces,omitempty"`
}

// BriefReview is a review without what was checked.
type BriefReview struct {
	CommentID string          `json:"comment_id"`
	By        string          `json:"by"`
	At        string          `json:"at"`
	Verdict   string          `json:"verdict"`
	SHA       string          `json:"sha,omitempty"`
	Summary   string          `json:"summary"`
	Points    []ReviewPointIO `json:"points,omitempty"`
	// HandedOverSince: the work was handed over after this verdict, so its points
	// may be fixed.
	HandedOverSince bool `json:"handed_over_since,omitempty"`
}

// BriefLeftOut says what the full view has besides.
type BriefLeftOut struct {
	Reviews   int      `json:"reviews,omitempty"`
	Decisions int      `json:"decisions,omitempty"`
	Closed    []string `json:"closed_questions,omitempty"` // ids of the answered and the returned ones
	// Cut names the parts that were too long to give whole.
	Cut []string `json:"cut,omitempty"`
}

// checkView refuses a view that get_task does not have.
func checkView(in *GetTaskIn) error {
	switch {
	case in.View == "":
		return nil
	case in.View != viewBrief:
		return errx.Validation(`view must be "brief", or left out for the full task`)
	case in.Comments || in.CommentsLimit != 0 || in.CommentsBefore != "" || in.CommentsBy != "":
		return errx.Validation(`view "brief" chooses the comments itself: leave out comments and what goes with it, or leave out view`)
	}
	return nil
}

func (s *Server) briefTask(ctx context.Context, key string) (TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		return TaskOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return TaskOut{}, err
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return TaskOut{}, err
	}
	v := s.view(ctx, t, idx, false)
	v.Links = fromModelLinks(t.Links)
	v.Attachments, v.ProjectFiles = s.attachmentsView(ctx, t)
	s.taskLinkKeys(ctx, t, &v)
	b := briefOf(comments, t)

	c := cutter{out: &b.LeftOut}
	c.part("description", briefDescription)
	v.Description = c.cut(t.Description)
	c.part("scenarios", briefScenarios)
	v.Scenarios = scenariosView(t)
	for i := range v.Scenarios {
		v.Scenarios[i].Text = c.cut(v.Scenarios[i].Text)
	}
	v.Questions = openQuestions(t, &c)
	if b.Review != nil {
		nameScenarios(t, b.Review.Points)
	}
	b.cut(&c)
	if v.LastAssignment, err = s.endView(ctx, t); err != nil {
		return TaskOut{}, err
	}
	return TaskOut{Task: v, Brief: b, CI: s.taskCI(ctx, t.ID)}, nil
}

// briefOf picks the comments that still hold. comments are the oldest first.
func briefOf(comments []*taskmodel.Comment, t *taskmodel.Task) *BriefView {
	b := &BriefView{}
	for _, c := range comments {
		if c.Review != nil {
			b.LeftOut.Reviews++
		}
		if isSpecReview(c) {
			v := commentView(c)
			b.SpecReview = &v
		}
	}
	if last, sha, since := taskmodel.LastVerdict(taskmodel.OwnComments(comments)); last != nil {
		b.LeftOut.Reviews--
		v := commentView(last)
		b.Review = &BriefReview{CommentID: v.ID, By: v.By, At: v.At, Verdict: last.Review.Verdict, SHA: sha, Summary: last.Review.Summary, Points: v.Review.Points, HandedOverSince: since}
	}
	decided := taskmodel.CurrentDecisions(comments, t.Questions, t.Prompts())
	b.LeftOut.Decisions = max(0, len(decided)-maxBriefDecisions)
	for _, d := range decided[:min(len(decided), maxBriefDecisions)] {
		var v BriefDecision
		for _, c := range d.Said {
			v.Comments = append(v.Comments, commentView(c))
		}
		for _, c := range d.Replaced {
			v.Replaces = append(v.Replaces, c.ID.Hex())
		}
		b.Decisions = append(b.Decisions, v)
	}
	return b
}

// openQuestions are the questions that still need an answer, without what the two
// models said and the commits: the comments and the full view have them.
func openQuestions(t *taskmodel.Task, c *cutter) (open []QuestionView) {
	c.part("questions", briefQuestions)
	all := questionsView(t)
	for i := range all {
		q := &all[i]
		if !t.Questions[i].Open() {
			c.out.Closed = append(c.out.Closed, q.ID)
			continue
		}
		open = append(open, QuestionView{
			ID: q.ID, AskedBy: q.AskedBy, Status: q.Status,
			Text: c.cut(q.Text), Recommended: c.cut(q.Recommended), OwnerHands: c.cut(q.OwnerHands), Why: c.cut(q.Why), Tried: c.cut(q.Tried),
		})
	}
	return open
}

// specReview is how the comment with the review of a task's text starts.
var specReview = regexp.MustCompile(`(?i)^[\s#*]*spec review\b`)

func isSpecReview(c *taskmodel.Comment) bool {
	return c.Review == nil && c.DeletedAt == nil && c.MergedFrom == "" && specReview.MatchString(c.Body)
}

// cut shortens the parts that came from comments.
func (b *BriefView) cut(c *cutter) {
	if r := b.Review; r != nil {
		c.part("review", briefReview)
		r.Summary = c.cut(r.Summary)
		for i := range r.Points {
			p := &r.Points[i]
			p.What, p.Fix, p.Where = c.cut(p.What), c.cut(p.Fix), c.cut(p.Where)
		}
		for i := range r.Points { // after what all of them say
			p := &r.Points[i]
			p.Scenario, p.NoTest = c.cut(p.Scenario), c.cut(p.NoTest)
		}
	}
	c.part("decisions", briefDecisions)
	for _, d := range b.Decisions {
		for i := range d.Comments {
			d.Comments[i].Body = c.cut(d.Comments[i].Body)
		}
	}
	if b.SpecReview != nil {
		c.part("spec_review", briefSpecReview)
		b.SpecReview.Body = c.cut(b.SpecReview.Body)
	}
}

// cutter gives the texts of one part until its characters are used up.
type cutter struct {
	out  *BriefLeftOut
	name string
	left int
}

func (c *cutter) part(name string, limit int) { c.name, c.left = name, limit }

func (c *cutter) cut(s string) string {
	r := []rune(s)
	if len(r) <= c.left {
		c.left -= len(r)
		return s
	}
	if !slices.Contains(c.out.Cut, c.name) {
		c.out.Cut = append(c.out.Cut, c.name)
	}
	s = string(r[:c.left]) + "…"
	c.left = 0
	return s
}
