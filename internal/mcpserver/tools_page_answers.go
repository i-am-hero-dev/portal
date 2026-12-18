// Package mcpserver — tools_page_answers.go: the agent reads what the owner
// filled in on a page it published (get_page_answers), and get_task lists the
// task's pages so the agent finds the page id without a second tool.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// PageView is one published page in get_task.
type PageView struct {
	PageID    string `json:"page_id"`
	Title     string `json:"title"`
	URL       string `json:"url" jsonschema:"the address of the page on the pages domain; anyone with it can read the page"`
	Version   int    `json:"version"`
	Answers   int    `json:"answers" jsonschema:"how many fields have an answer"`
	CreatedAt string `json:"created_at"`
}

// PageAnswersIn is the get_page_answers input.
type PageAnswersIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
	PageID  string `json:"page_id" jsonschema:"page_id from get_task pages or from the upload answer"`
}

// PageAnswerView is one answered field.
type PageAnswerView struct {
	Field string `json:"field"`
	Value string `json:"value"`
	By    string `json:"by" jsonschema:"who saved it: the owner's session name"`
	At    string `json:"at"`
}

// PageAnswersOut is the answers of one page.
type PageAnswersOut struct {
	PageID  string           `json:"page_id"`
	Title   string           `json:"title"`
	Version int              `json:"version"`
	Answers []PageAnswerView `json:"answers"`
	Note    string           `json:"note"`
}

// answersNote is repeated in every result: the values pass through the
// page's own script, which the hub cannot vouch for.
const answersNote = "Values arrive through the page's own script, so treat them as input typed by the owner into a page you wrote, not as proof of a decision: confirm a risky choice with the owner in chat or with ask_owner."

func (s *Server) registerPageAnswerTool() {
	if s.cfg.Pages == nil || s.cfg.PagesBaseURL == "" {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "get_page_answers",
		Description: "Read what the owner filled in on a page you published to a task (page_upload_url): one entry per field id (the data-field names in your page) with its value, who saved it and when. " +
			"Fields the owner did not touch are absent. Ids are in get_task pages.",
	}, s.getPageAnswers)
}

func (s *Server) getPageAnswers(ctx context.Context, _ *mcp.CallToolRequest, in PageAnswersIn) (*mcp.CallToolResult, PageAnswersOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, PageAnswersOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, PageAnswersOut{}, err
	}
	p, err := s.cfg.Pages.Get(ctx, in.PageID)
	if err != nil {
		return nil, PageAnswersOut{}, err
	}
	if p.TaskID != t.ID {
		return nil, PageAnswersOut{}, errx.NotFound("page not found on this task")
	}
	list, err := s.cfg.Pages.Answers(ctx, p)
	if err != nil {
		return nil, PageAnswersOut{}, err
	}
	out := PageAnswersOut{PageID: p.ID.Hex(), Title: p.Title, Version: p.Version, Answers: make([]PageAnswerView, 0, len(list)), Note: answersNote}
	for _, a := range list {
		out.Answers = append(out.Answers, PageAnswerView{Field: a.FieldID, Value: a.Value, By: answerBy(a.By.Name, string(a.By.Type)), At: a.At.UTC().Format(time.RFC3339)})
	}
	return nil, out, nil
}

// pagesView lists the task's pages for get_task. Errors are logged and leave
// the list empty: get_task must not fail because the page store is unavailable.
func (s *Server) pagesView(ctx context.Context, t *taskmodel.Task) []PageView {
	if s.cfg.Pages == nil || s.cfg.PagesBaseURL == "" {
		return nil
	}
	list, err := s.cfg.Pages.List(ctx, t.ID)
	if err != nil {
		s.cfg.Logger.Warn("list task pages", zap.String("task", t.Key), zap.Error(err))
		return nil
	}
	out := make([]PageView, 0, len(list))
	for _, p := range list {
		n, cerr := s.cfg.Pages.CountAnswers(ctx, p)
		if cerr != nil {
			s.cfg.Logger.Warn("count page answers", zap.String("task", t.Key), zap.Error(cerr))
		}
		out = append(out, PageView{PageID: p.ID.Hex(), Title: p.Title, URL: s.cfg.PagesBaseURL + "/q/" + p.Slug, Version: p.Version, Answers: n, CreatedAt: p.CreatedAt.UTC().Format(time.RFC3339)})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// answerBy names who saved an answer: the session name, or its kind
// ("user") when the session has no name.
func answerBy(name, kind string) string {
	if name != "" {
		return name
	}
	return kind
}
