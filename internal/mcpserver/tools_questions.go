package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// QuestionIn is one question of ask_owner.
type QuestionIn struct {
	Text        string `json:"text" jsonschema:"the decision you need, one question, max 1000 characters"`
	Why         string `json:"why,omitempty" jsonschema:"why it matters / what depends on it, max 1000 characters"`
	Recommended string `json:"recommended,omitempty" jsonschema:"your recommended answer, written so the owner can accept it as is; max 2000 characters"`
	Answer      string `json:"answer,omitempty" jsonschema:"only for a decision the owner already gave you in the chat (e.g. a grilling): their answer, in their words; the question is stored answered. Never your own guess. Max 4000 characters"`
}

// AskOwnerIn is the ask_owner input.
type AskOwnerIn struct {
	TaskKey   string       `json:"task_key" jsonschema:"task key such as HERO-12"`
	Questions []QuestionIn `json:"questions" jsonschema:"1 to 10 questions; a task holds at most 30"`
	SessionID string       `json:"session_id,omitempty" jsonschema:"your own Claude Code session id (as in the iamhero messages you get); with it the owner's answer is sent back to this session"`
}

// AskOwnerOut names the ids the questions got.
type AskOwnerOut struct {
	IDs  []string `json:"ids"`
	Note string   `json:"note"`
}

// QuestionView is a question in get_task.
type QuestionView struct {
	ID           string `json:"id"`
	Text         string `json:"text"`
	Why          string `json:"why,omitempty"`
	Recommended  string `json:"recommended,omitempty"`
	AskedBy      string `json:"asked_by"`
	Status       string `json:"status"` // open or answered
	Answer       string `json:"answer,omitempty"`
	AnsweredWith string `json:"answered_with,omitempty"` // recommended, own or chat
}

func questionsView(t *taskmodel.Task) []QuestionView {
	if len(t.Questions) == 0 {
		return nil
	}
	out := make([]QuestionView, 0, len(t.Questions))
	for i := range t.Questions {
		q := &t.Questions[i]
		v := QuestionView{ID: q.ID, Text: q.Text, Why: q.Why, Recommended: q.Recommended, AskedBy: q.AskedBy, Status: "open", Answer: q.Answer, AnsweredWith: q.AnsweredWith}
		if !q.Open() {
			v.Status = "answered"
		}
		out = append(out, v)
	}
	return out
}

func (s *Server) addQuestionTool() {
	addTool(s.mcp, &mcp.Tool{
		Name: "ask_owner",
		Description: "Ask the owner decisions you need, as questions on a task (not buried in a comment). Give each a recommended answer: the owner accepts it in one click or writes their own. " +
			"Answers come back in get_task (questions[].status answered, answer, answered_with) and as a comment. Pass your own session_id (from the iamhero messages you get): the owner's answer is then sent to your session as a message \"<KEY> <Qn> answered: …\", so you need not poll get_task; without it the answer goes to the task's claim holder or last session. One decision per question. " +
			"After a grilling or any decision the owner made in the chat, record each question with the owner's answer in answer (stored answered, shown as answered in chat). " +
			"Example: {\"task_key\":\"HERO-12\",\"questions\":[{\"text\":\"Store eval cases in the repo or in the vault?\",\"why\":\"the repo is mirrored to open source\",\"recommended\":\"In the private repo, under evals/\"}]}",
	}, s.askOwner)
}

func (s *Server) askOwner(ctx context.Context, _ *mcp.CallToolRequest, in AskOwnerIn) (*mcp.CallToolResult, AskOwnerOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, AskOwnerOut{}, err
	}
	desk, ok := s.cfg.Tasks.(task.QuestionDesk)
	if !ok {
		return nil, AskOwnerOut{}, errx.Validation("questions are not available on this server")
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	items := make([]task.QuestionInput, 0, len(in.Questions))
	for _, q := range in.Questions {
		items = append(items, task.QuestionInput{Text: q.Text, Why: q.Why, Recommended: q.Recommended, Answer: q.Answer, SessionID: in.SessionID})
	}
	_, added, err := desk.AskQuestions(ctx, t.ID.Hex(), items)
	if err != nil {
		return nil, AskOwnerOut{}, err
	}
	out := AskOwnerOut{Note: "the owner sees them on the task page and on /questions; read the answers with get_task"}
	for i := range added {
		out.IDs = append(out.IDs, added[i].ID)
	}
	return nil, out, nil
}
