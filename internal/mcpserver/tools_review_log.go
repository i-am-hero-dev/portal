// Package mcpserver — tools_review_log.go: what was reviewed. list_verdicts is
// the news of a project since a time, review_history the rounds of one task.
package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const (
	// defaultVerdictSpan is how far back list_verdicts looks without since.
	defaultVerdictSpan = 24 * time.Hour
	// sinceOverlap: a verdict gets its time a moment before it is stored, so the
	// next read starts a little earlier than this one ended.
	sinceOverlap = 5 * time.Second
	timeMillis   = "2006-01-02T15:04:05.000Z07:00"
)

// ListVerdictsIn is the list_verdicts input.
type ListVerdictsIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	Since      string `json:"since,omitempty" jsonschema:"only verdicts from this time on: RFC3339 or YYYY-MM-DD (midnight UTC); default the last 24 hours. Pass next_since of your last answer to get what is new"`
	Before     string `json:"before,omitempty" jsonschema:"the next, older page: next_before of the last answer, as it is. It keeps the since of the first page, so leave since out"`
	Limit      int    `json:"limit,omitempty" jsonschema:"1-200, default 50"`
}

// VerdictView is one verdict without the text of its points.
type VerdictView struct {
	TaskKey string `json:"task_key"`
	Title   string `json:"title"`
	// Status is the task's status now, not at the time of the verdict.
	Status string `json:"status"`
	ReviewEntry
}

// ReviewEntry is a verdict or a report in one line.
type ReviewEntry struct {
	CommentID string `json:"comment_id"`
	At        string `json:"at"`
	By        string `json:"by"`
	ByType    string `json:"by_type"`
	Verdict   string `json:"verdict,omitempty"`
	SHA       string `json:"sha,omitempty"` // the reviewed commit
	Summary   string `json:"summary"`
	// Points counts the findings by severity: {"blocker":1,"nit":2}.
	Points          map[string]int `json:"points,omitempty"`
	ReviewerUnknown bool           `json:"reviewer_unknown,omitempty"`
	FollowUpTask    string         `json:"follow_up_task,omitempty"` // has the findings that did not send the task back
}

// ListVerdictsOut lists verdicts, newest first.
type ListVerdictsOut struct {
	Verdicts []VerdictView `json:"verdicts"`
	// NextSince goes into since of the next look at the project. A verdict of the
	// last seconds may come again then, with the same comment_id. Only the first
	// page has it: a later one would skip what was written in between.
	NextSince string `json:"next_since,omitempty"`
	// NextBefore goes into before for the next, older page; empty on the last.
	NextBefore string `json:"next_before,omitempty"`
}

// HistoryEntry is one step of a task's review: a report of who works on it, or
// a verdict.
type HistoryEntry struct {
	Destinations []findingDestination `json:"destinations,omitempty"`
	Kind         string               `json:"kind"` // verdict or report
	Nits         []ReviewPointIO      `json:"nits,omitempty" jsonschema:"nits among follow-ups only, kept in the review without creating work; reviews from before 31 Dec 2026 may have theirs filed in follow_up_task"`
	ReviewEntry
	State   string   `json:"state,omitempty"`   // of a report: working, ready_for_review, blocked
	Commits []string `json:"commits,omitempty"` // of a report
	// PreReads are of a report: [] means nobody read the work before, a missing
	// field that the report does not say.
	PreReads []taskmodel.PreRead `json:"pre_reads,omitzero"`
	// MergedFrom is the task the entry was written on, when that one was merged
	// into this one.
	MergedFrom string `json:"merged_from,omitempty"`
}

// ReviewHistoryOut is the history of one task, newest first.
type ReviewHistoryOut struct {
	TaskKey string         `json:"task_key"`
	Status  string         `json:"status"`
	Entries []HistoryEntry `json:"entries"`
	// More: the task has older entries than the 200 shown.
	More bool `json:"more,omitempty"`
}

func (s *Server) registerReviewLogTools() {
	if s.cfg.ReviewLog == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "list_verdicts",
		Description: "The review verdicts of a project since a time, newest first: task, status, commit, ok or back, reviewer, summary and how many points. " +
			"Default the last 24 hours. next_since goes into since the next time you look. While the answer has next_before there are older ones: read them with before first. The points themselves are in get_task reviews. " +
			"Example: {\"project_key\":\"HERO\",\"since\":\"2026-12-24T10:00:00Z\"}.",
		Annotations: readOnly,
	}, s.listVerdicts)
	addTool(s.mcp, &mcp.Tool{
		Name: "review_history",
		Description: "How the review of one task went: its verdicts and progress reports together, newest first, including nits among follow-ups, kept in the review (state or verdict, commits, who, when, summary; of a hand-over also pre_reads, who read the work before it). " +
			"Example: {\"task_key\":\"HERO-12\"}.",
		Annotations: readOnly,
	}, s.reviewHistory)
}

func (s *Server) listVerdicts(ctx context.Context, _ *mcp.CallToolRequest, in ListVerdictsIn) (*mcp.CallToolResult, ListVerdictsOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, ListVerdictsOut{}, err
	}
	if in.Limit < 0 || in.Limit > task.MaxVerdicts {
		return nil, ListVerdictsOut{}, errx.Validation("limit must be between 1 and 200")
	}
	now := utc.Now()
	q := task.VerdictQuery{Limit: in.Limit}
	var err error
	if in.Before != "" {
		err = readCursor(in.Before, &q)
	} else if q.Since, err = timeField("since", in.Since); q.Since.IsZero() {
		q.Since = now.Add(-defaultVerdictSpan)
	}
	if err != nil {
		return nil, ListVerdictsOut{}, err
	}
	// The project is looked up in what the caller may see; the verdicts are then
	// read by its id.
	p, err := s.projectByKey(ctx, in.ProjectKey)
	if err != nil {
		return nil, ListVerdictsOut{}, err
	}
	q.ProjectID = p.ID
	rows, more, err := s.cfg.ReviewLog.ProjectVerdicts(ctx, q)
	if err != nil {
		return nil, ListVerdictsOut{}, err
	}
	out := ListVerdictsOut{Verdicts: make([]VerdictView, 0, len(rows))}
	if in.Before == "" {
		out.NextSince = now.Add(-sinceOverlap).Format(timeMillis)
	}
	for _, r := range rows {
		out.Verdicts = append(out.Verdicts, VerdictView{TaskKey: r.Task.Key, Title: r.Task.Title, Status: r.Task.Status, ReviewEntry: reviewEntry(&r.Comment)})
	}
	if more {
		out.NextBefore = pageCursor(q.Since, rows[len(rows)-1])
	}
	return nil, out, nil
}

func (s *Server) reviewHistory(ctx context.Context, _ *mcp.CallToolRequest, in TaskKeyIn) (*mcp.CallToolResult, ReviewHistoryOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, ReviewHistoryOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, ReviewHistoryOut{}, err
	}
	rows, more, err := s.cfg.ReviewLog.TaskHistory(ctx, t.ID)
	if err != nil {
		return nil, ReviewHistoryOut{}, err
	}
	out := ReviewHistoryOut{TaskKey: t.Key, Status: t.Status, Entries: make([]HistoryEntry, 0, len(rows)), More: more}
	for _, c := range rows {
		e := HistoryEntry{Kind: "verdict", ReviewEntry: reviewEntry(c), MergedFrom: c.MergedFrom}
		if c.Review != nil {
			e.Destinations = destinations(c.Review)
			for _, p := range c.Review.FollowUps {
				if p.Severity == taskmodel.SeverityNit {
					p.ScenarioID = "" // it may name another scenario by now
					e.Nits = append(e.Nits, ReviewPointIO(p))
				}
			}
		}
		if c.Report != nil {
			e.Kind, e.State, e.Summary = "report", c.Report.State, c.Report.Summary
			e.PreReads = c.Report.PreReads
			for _, commit := range c.Report.Commits {
				e.Commits = append(e.Commits, commit.SHA)
			}
		}
		out.Entries = append(out.Entries, e)
	}
	return nil, out, nil
}

// reviewEntry has the author and time of any comment, and the verdict of a review.
func reviewEntry(c *taskmodel.Comment) ReviewEntry {
	v := commentView(c)
	e := ReviewEntry{CommentID: v.ID, At: v.At, By: v.By, ByType: v.ByType}
	if r := c.Review; r != nil {
		e.Verdict, e.SHA, e.Summary, e.ReviewerUnknown, e.FollowUpTask = r.Verdict, r.SHA, r.Summary, r.ReviewerUnknown, r.FollowUpTask
		for _, p := range r.Points {
			if e.Points == nil {
				e.Points = map[string]int{}
			}
			e.Points[p.Severity]++
		}
	}
	return e
}

// pageCursor names the last verdict of a page by time and id, with the since of
// the read, so that the next page needs nothing else.
func pageCursor(since time.Time, last *task.ProjectVerdict) string {
	return fmt.Sprintf("%d_%d_%s", since.UnixMilli(), last.CreatedAt.UnixMilli(), last.ID.Hex())
}

func readCursor(raw string, q *task.VerdictQuery) error {
	bad := errx.Validation("before must be next_before of the last answer, as it is")
	parts := strings.Split(strings.TrimSpace(raw), "_")
	if len(parts) != 3 {
		return bad
	}
	since, errSince := strconv.ParseInt(parts[0], 10, 64)
	at, errAt := strconv.ParseInt(parts[1], 10, 64)
	id, errID := bson.ObjectIDFromHex(parts[2])
	if errSince != nil || errAt != nil || errID != nil {
		return bad
	}
	q.Since, q.Before, q.BeforeID = time.UnixMilli(since).UTC(), time.UnixMilli(at).UTC(), id
	return nil
}
