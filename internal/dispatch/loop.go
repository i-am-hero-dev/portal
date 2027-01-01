package dispatch

import (
	"context"
	"fmt"
	"strings"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// systemPrompt tells the model its only job. It is fixed text (no dates or
// ids), so the prefix stays the same across calls.
const systemPrompt = `You route the owner's instruction to their running Claude Code sessions.
Call list_sessions first. Pick the session(s) the instruction is about: by task key, machine, folder, branch, or "all active".
Then call send_session_message once per chosen session. Write the message as a direct, self-contained instruction to that agent, in the same language as the owner's instruction; keep the owner's meaning, add nothing they did not ask for.
If no session fits, or the choice is ambiguous, send nothing and say why. Never invent a session id.
Finish with one short line saying what you sent to whom, naming sessions by task key or machine (no ids, paths or branches).`

// run is the state of one dispatch.
type run struct {
	svc   *Service
	res   *Result
	sends int
	// project limits the sessions; the zero id is no limit.
	project bson.ObjectID
}

func (r *run) loop(ctx context.Context, instruction string) (*Result, error) {
	msgs := []anthropicsdk.MessageParam{anthropicsdk.NewUserMessage(anthropicsdk.NewTextBlock(instruction))}
	for turn := 0; turn < maxTurns; turn++ {
		resp, err := r.svc.cfg.Messages.New(ctx, &anthropicsdk.MessageNewParams{
			Model:     r.svc.cfg.Model,
			MaxTokens: 4000,
			System:    []anthropicsdk.TextBlockParam{{Text: systemPrompt}},
			Messages:  msgs,
			Tools:     tools(),
		})
		if err != nil {
			return nil, fmt.Errorf("dispatch: messages api: %w", err)
		}
		msgs = append(msgs, resp.ToParam())
		var results []anthropicsdk.ContentBlockParamUnion
		var text strings.Builder
		for i := range resp.Content {
			switch v := resp.Content[i].AsAny().(type) {
			case anthropicsdk.TextBlock:
				text.WriteString(v.Text)
			case anthropicsdk.ToolUseBlock:
				out, isErr := r.call(ctx, v.Name, v.JSON.Input.Raw())
				results = append(results, anthropicsdk.NewToolResultBlock(v.ID, out, isErr))
			}
		}
		if resp.StopReason != anthropicsdk.StopReasonToolUse {
			r.res.Reply = strings.TrimSpace(text.String())
			if resp.StopReason == anthropicsdk.StopReasonRefusal && r.res.Reply == "" {
				r.res.Reply = "The model declined this instruction."
			}
			logctx.L(ctx, r.svc.cfg.Logger).Info("dispatch done", zap.Int("turns", turn+1), zap.Int("sent", len(r.res.Sent)))
			return r.res, nil
		}
		// All tool results of one turn go back in one user message.
		msgs = append(msgs, anthropicsdk.NewUserMessage(results...))
	}
	// Out of turns: whatever was sent stays sent; say so.
	r.res.Reply = "Stopped after too many steps."
	return r.res, nil
}
