// Package assistant — service.go: one assistant turn on a task.
package assistant

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/assistant/protocol"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Errors shown to the user.
var (
	ErrOff      = errx.Validation("the assistant is not configured")
	ErrDayLimit = errx.Validation("today's assistant budget is used up; it resets at midnight UTC")
	ErrEmpty    = errx.Validation("write a message first")
)

// Tokens mints and revokes the short-lived MCP token of a turn.
type Tokens interface {
	Create(ctx context.Context, in *apitoken.CreateInput) (*tokenmodel.Token, string, error)
	Revoke(ctx context.Context, id string) error
}

// Config holds what a turn needs besides the stores.
type Config struct {
	MCPURL  string // https://iamhero.dev/mcp
	Model   string
	TurnUSD string  // per turn, passed to the CLI
	DayUSD  float64 // per tenant per UTC day
}

// Service runs turns.
type Service struct {
	cfg    Config
	store  *Store
	runner *Runner
	tasks  task.Service
	tokens Tokens
	files  FileAdder            // nil = no attachments in the chat
	plan   entitlements.Checker // nil = no plan limits (HERO-260)
	log    *zap.Logger
}

// NewService creates the service; runner nil = assistant off.
func NewService(cfg Config, store *Store, runner *Runner, tasks task.Service, tokens Tokens, log *zap.Logger) *Service {
	return &Service{cfg: cfg, store: store, runner: runner, tasks: tasks, tokens: tokens, log: log}
}

// Enabled reports whether turns can run.
func (s *Service) Enabled() bool { return s.runner != nil }

// Store exposes the conversation store to the handler.
func (s *Service) Store() *Store { return s.store }

// Turn stores the user's message, runs it and stores what comes back,
// calling emit for each event as it arrives (for the browser stream).
// ups are files sent with the message (HERO-126); a message may be files only.
func (s *Service) Turn(ctx context.Context, taskID, text string, ups []Upload, emit func(*Message)) error {
	if s.runner == nil {
		return ErrOff
	}
	text = strings.TrimSpace(text)
	if text == "" && len(ups) == 0 {
		return ErrEmpty
	}
	if err := s.checkUploads(ups); err != nil {
		return err
	}
	if len([]rune(text)) > 4000 {
		return errx.Validation("message must be 4000 characters or fewer")
	}
	t, err := s.tasks.GetByID(ctx, taskID)
	if err != nil {
		return err
	}
	spent, err := s.store.SpentToday(ctx)
	if err != nil {
		return err
	}
	if spent >= s.cfg.DayUSD {
		return ErrDayLimit
	}
	if s.plan != nil {
		// One turn is one AI call against the plan; the refusal says what
		// the plan allows. Checked before anything is stored or minted.
		if err = s.plan.Spend(ctx, entitlements.QuotaLLMCalls); err != nil {
			return err
		}
	}
	var wire []protocol.File
	user := &Message{TaskID: t.ID, Role: RoleUser, Text: text}
	if len(ups) > 0 {
		if user.Files, wire, err = s.storeUploads(ctx, t.ID, ups); err != nil {
			return err
		}
	}
	if aerr := s.store.Add(ctx, user); aerr != nil {
		return aerr
	}
	emit(user)

	tokID, token, err := s.mintToken(ctx)
	if err != nil {
		return err
	}
	// The token lives for this turn only.
	defer func() {
		if rerr := s.tokens.Revoke(context.WithoutCancel(ctx), tokID); rerr != nil {
			s.log.Warn("revoke assistant token", zap.Error(rerr))
		}
	}()

	req := protocol.RunRequest{
		Prompt: text, SystemPrompt: systemPrompt(t), Resume: s.store.Session(ctx, t.ID),
		Model: s.cfg.Model, MaxBudgetUSD: s.cfg.TurnUSD, MCPURL: s.cfg.MCPURL, MCPToken: token,
		Files: wire,
	}
	var answer strings.Builder
	runErr := s.runner.Run(ctx, &req, func(ev protocol.Event) {
		switch ev.Type {
		case protocol.EventText:
			answer.WriteString(ev.Text)
			emit(&Message{TaskID: t.ID, Role: RoleAssistant, Text: ev.Text})
		case protocol.EventTool:
			m := &Message{TaskID: t.ID, Role: RoleTool, Tool: ev.Tool, Input: ev.Input}
			s.save(ctx, m)
			emit(m)
		case protocol.EventDone:
			s.save(ctx, &Message{TaskID: t.ID, Role: RoleAssistant, Text: answer.String(), CostUSD: ev.CostUSD})
			if ev.SessionID != "" {
				if err := s.store.SetSession(ctx, t.ID, ev.SessionID); err != nil {
					s.log.Warn("save assistant session", zap.Error(err))
				}
			}
		case protocol.EventError:
			m := &Message{TaskID: t.ID, Role: RoleError, Text: ev.Message}
			s.save(ctx, m)
			emit(m)
		}
	})
	return runErr
}

func (s *Service) save(ctx context.Context, m *Message) {
	if err := s.store.Add(context.WithoutCancel(ctx), m); err != nil {
		s.log.Warn("save assistant message", zap.Error(err))
	}
}

// mintToken creates the turn's agent token for the signed-in user.
func (s *Service) mintToken(ctx context.Context) (id, plain string, err error) {
	tctx := actor.Set(ctx, actor.Actor{ID: tenant.MustGet(ctx), Type: actor.TypeUser})
	in := &apitoken.CreateInput{
		Name: TokenName, Scopes: []string{tokenmodel.ScopeTasksWrite}, ActorType: string(actor.TypeAgent), System: true,
	}
	// An area-limited session (or token) must not widen itself through the
	// assistant: the turn's token gets the caller's areas, so the MCP calls it
	// makes see exactly what the caller sees (HERO-264). Empty areas = all.
	if sc := areascope.From(ctx); sc != nil {
		in.Areas = append([]string(nil), sc.Areas...)
	}
	t, plain, err := s.tokens.Create(tctx, in)
	if err != nil {
		return "", "", fmt.Errorf("mint assistant token: %w", err)
	}
	return t.ID.Hex(), plain, nil
}

// TokenName names the per-turn tokens (the tokens page hides revoked ones).
const TokenName = "Assistant"

// systemPrompt gives the model the task it is looking at and the rules.
func systemPrompt(t *taskmodel.Task) string {
	var b strings.Builder
	b.WriteString("You are the iamhero assistant, inside the user's personal GTD task tracker. ")
	b.WriteString("You act only through the iamhero tools (tasks, projects, inbox, comments, tags, reports). ")
	b.WriteString("Ask before deleting anything or changing many tasks at once. Be brief. Answer in the user's language.\n\n")
	fmt.Fprintf(&b, "The user is looking at task %s: %q (status %s, priority %s).\n", t.Key, t.Title, t.Status, t.Priority)
	if t.DueAt != nil {
		fmt.Fprintf(&b, "Due %s.\n", t.DueAt.UTC().Format("2006-01-02"))
	}
	if d := strings.TrimSpace(t.Description); d != "" {
		if r := []rune(d); len(r) > 3000 {
			d = string(r[:3000]) + "…"
		}
		b.WriteString("Description:\n" + d + "\n")
	}
	b.WriteString("Use get_task " + t.Key + " for full details and list_tasks project_key=" + projectKey(t.Key) + " for its project.")
	return b.String()
}

func projectKey(key string) string {
	if i := strings.LastIndexByte(key, '-'); i > 0 {
		if _, err := strconv.Atoi(key[i+1:]); err == nil {
			return key[:i]
		}
	}
	return key
}
