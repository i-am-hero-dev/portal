package mcpserver

import (
	"context"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// AnswerReadingIn is the answer_reading input.
type AnswerReadingIn struct {
	TaskKey    string   `json:"task_key" jsonschema:"task key such as HERO-12"`
	ReadingID  string   `json:"reading_id" jsonschema:"the id you were given with the request"`
	Outcome    string   `json:"outcome" jsonschema:"ready: an agent can start with this text and your notes; back: something has to be settled first"`
	Goal       string   `json:"goal" jsonschema:"does the task serve the goal it belongs to? Max 600 characters, like every text here"`
	Fit        string   `json:"fit" jsonschema:"which domains, rules and docs it touches, and whether it contradicts one of them"`
	Size       string   `json:"size" jsonschema:"can one agent finish it and one reviewer read it?"`
	Done       string   `json:"done" jsonschema:"do the scenarios show when it is done, and does the tier fit?"`
	Points     []string `json:"points,omitempty" jsonschema:"with back only, required there: what has to be settled, and what would settle it. Max 12 items, like every list here"`
	States     []string `json:"states" jsonschema:"required, an empty list says there are none: states the work has to know, and who changes them"`
	Races      []string `json:"races" jsonschema:"required, an empty list says there are none: orders of events that can go wrong"`
	Tests      []string `json:"tests" jsonschema:"required, an empty list says there are none: cases the tests have to cover"`
	OutOfScope []string `json:"out_of_scope" jsonschema:"required, an empty list says there are none: what not to touch"`
	Tier       string   `json:"tier,omitempty" jsonschema:"only when the predicted tier is wrong: the right one, a name of get_project task_tiers"`
	SessionID  string   `json:"session_id,omitempty" jsonschema:"your own session id (Codex: codex- and $CODEX_THREAD_ID). A hosted session leaves it out"`
}

// AnswerReadingOut confirms the answer.
type AnswerReadingOut struct {
	TaskKey   string `json:"task_key"`
	CommentID string `json:"comment_id"`
	Outcome   string `json:"outcome"`
	Note      string `json:"note,omitempty"`
}

// ReadingView is the review of a task's text.
type ReadingView struct {
	ReadingID string `json:"reading_id" jsonschema:"also the id of the comment with the answer"`
	SessionID string `json:"session_id"`
	Outcome   string `json:"outcome,omitempty" jsonschema:"ready or back; empty: no answer yet"`
	StartedAt string `json:"started_at"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Expired   bool   `json:"expired,omitempty"`
	Ended     string `json:"ended,omitempty" jsonschema:"why nobody reads it any more; it takes no answer"`
	Text      string `json:"text,omitempty" jsonschema:"what the reader judges: the task as it was when the reading started"`
	Outdated  bool   `json:"outdated,omitempty" jsonschema:"the text changed since: it has to be read again"`
}

// WithTaskReader holds tasks back until their text was read.
func (s *Server) WithTaskReader(r TaskReader) *Server {
	s.reader = r
	addTool(s.mcp, &mcp.Tool{
		Name: toolAnswerReading,
		Description: "The answer of the session that was asked to read the text of a task before anybody works on it (start_review with kind task). It becomes a comment that starts with \"Spec review\". Only that session can answer, once. " +
			"Example: {\"task_key\":\"HERO-12\",\"reading_id\":\"<id>\",\"outcome\":\"ready\",\"goal\":\"...\",\"fit\":\"...\",\"size\":\"...\",\"done\":\"...\",\"states\":[],\"races\":[\"...\"],\"tests\":[\"...\"],\"out_of_scope\":[]}.",
	}, s.answerReading)
	return s
}

func (s *Server) answerReading(ctx context.Context, _ *mcp.CallToolRequest, in AnswerReadingIn) (*mcp.CallToolResult, AnswerReadingOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeReviewsWrite); err != nil {
		return nil, AnswerReadingOut{}, err
	}
	if tok := tokenhandlers.TokenFromContext(ctx); tok != nil && tok.Reads {
		in.ReadingID = tok.ReviewID // its token says what it reads
	}
	id, err := bson.ObjectIDFromHex(strings.TrimSpace(in.ReadingID))
	if err != nil {
		return nil, AnswerReadingOut{}, errx.Validation("reading_id is the id you were given with the request")
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, AnswerReadingOut{}, err
	}
	ctx, unknown, err := s.asReviewer(ctx, in.SessionID)
	if err != nil {
		return nil, AnswerReadingOut{}, err
	}
	if unknown != "" {
		return nil, AnswerReadingOut{}, errx.Conflict("nothing was stored: " + unknown)
	}
	_, sid, _ := strings.Cut(actor.FromContext(ctx, "").ID, "#")
	stale, note, err := s.reader.Answer(ctx, t, id, sid, &taskread.Answer{
		Outcome: in.Outcome, Goal: in.Goal, Fit: in.Fit, Size: in.Size, Done: in.Done, Points: in.Points,
		States: in.States, Races: in.Races, Tests: in.Tests, OutOfScope: in.OutOfScope, Tier: in.Tier,
	})
	if err != nil {
		return nil, AnswerReadingOut{}, err
	}
	if stale {
		note = strings.TrimSuffix("the text changed while you read it, so it will be read again; "+note, "; ")
	}
	return nil, AnswerReadingOut{TaskKey: t.Key, CommentID: id.Hex(), Outcome: in.Outcome, Note: note}, nil
}

func readingView(t *taskmodel.Task, r *taskmodel.Reading) *ReadingView {
	if r == nil {
		return nil
	}
	v := &ReadingView{ReadingID: r.ID.Hex(), SessionID: r.SessionID, Outcome: r.Outcome, Ended: r.Ended, StartedAt: r.StartedAt.UTC().Format(time.RFC3339), Outdated: r.Hash != t.TextHash()}
	if r.Outcome == "" {
		v.ExpiresAt, v.Expired = r.ExpiresAt.UTC().Format(time.RFC3339), !r.ActiveAt(utc.Now())
	}
	return v
}
