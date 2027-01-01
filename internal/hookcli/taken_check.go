package hookcli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// takenBudget bounds the check of the assignments. With walBudget it stays under the 10 s
// that the plugin gives the hook.
const takenBudget = 2 * time.Second

// flightLimit is the most tasks that work_in_flight names: one that is not among so many
// may still wait.
const flightLimit = 200

// checkTaken answers a Stop event of a session that got a task and is about to stop without
// taking it, once for each: with neither a claim nor a question in iamhero nobody learns why. The
// stop is blocked once and the reason names the ways out. nil means there is nothing to
// say. This computer only knows whether to ask: the session got a message of iamhero. The hub knows
// which message was an assignment and what became of it. When it does not answer the
// stop passes: the hub itself ends an assignment that a session left.
func checkTaken(ctx context.Context, cfg Config, payload []byte) *walOutput {
	hook, ok := decodeObject(payload)
	if !ok {
		return nil
	}
	event, _ := hook["hook_event_name"].(string)
	session, _ := hook["session_id"].(string)
	path, _ := hook["transcript_path"].(string)
	again, _ := hook["stop_hook_active"].(bool)
	if event != "Stop" || again || session == "" || path == "" || strings.HasPrefix(session, piSessionPrefix) {
		return nil
	}
	pending := pendingIDs(cfg, session, path)
	if len(pending) == 0 {
		return nil
	}
	addIDs(gotFile(cfg, session), pending) // a later stop may ask again, and the child may pass over them
	ctx, cancel := context.WithTimeout(ctx, takenBudget)
	defer cancel()
	var out struct {
		Tasks []struct {
			TaskKey       string `json:"task_key"`
			Status        string `json:"status"`
			ClaimedBy     string `json:"claimed_by"`
			OpenQuestions int    `json:"open_questions"`
			Assignment    *struct {
				SessionID string `json:"session_id"`
				MessageID string `json:"message_id"`
				Expired   bool   `json:"expired"`
				Step      string `json:"step"`
				Busy      bool   `json:"session_busy"`
			} `json:"assignment"`
		} `json:"tasks"`
		Cut bool `json:"cut"`
	}
	if callTool(ctx, cfg, "work_in_flight", map[string]any{}, &out) != nil {
		return nil
	}
	var left, texts, told []string
	settled, unsure := slices.Clone(pending), out.Cut || len(out.Tasks) >= flightLimit
	for i := range out.Tasks {
		t := &out.Tasks[i]
		a := t.Assignment
		if a == nil || a.Expired || a.SessionID != session || t.ClaimedBy != "" {
			continue
		}
		unsure = unsure || a.MessageID == "" // sent, and its id is not stored yet
		if !slices.Contains(pending, a.MessageID) {
			continue
		}
		if a.Busy || t.OpenQuestions > 0 || t.Status == "hold" || t.Status == "review" {
			settled = slices.DeleteFunc(settled, func(id string) bool { return id == a.MessageID }) // a later stop asks again
			continue
		}
		told = append(told, a.MessageID)
		if a.Step == "settle_text" { // the step has no claim
			texts = append(texts, t.TaskKey)
			continue
		}
		left = append(left, t.TaskKey)
	}
	if unsure {
		settled = told
	}
	addIDs(settledFile(cfg, session), settled)
	var why *walOutput
	if len(left) > 0 {
		why = &walOutput{Decision: "block", Reason: takenReason(left, session)}
	}
	if len(texts) > 0 {
		why = both(why, &walOutput{Decision: "block", Reason: textReason(texts)})
	}
	return why
}

func textReason(keys []string) string {
	return fmt.Sprintf("You were handed the step to settle the text of %s and stop with the text unchanged. Do one of these for each: "+
		"settle the points of its newest \"Spec review\" comment with update_task, in the description or the scenarios, and do not claim the task; "+
		"or ask with ask_owner what only the owner can decide; or say why not with comment_task and then unassign_task it. This is said once.", strings.Join(keys, ", "))
}

func takenReason(keys []string, session string) string {
	return fmt.Sprintf("You were handed %s and stop with neither a claim nor a question in iamhero. Do one of these for each: "+
		`claim_task it with "session_id":%q and work on it; or ask with ask_owner what only the owner can decide, not in this chat, nobody may read it here; `+
		"or, when you will not take it, say why with comment_task and then unassign_task it. "+
		"This is said once. The orchestrator may give a task that you leave like this to another session after 10 minutes.", strings.Join(keys, ", "), session)
}

// both joins the answers of two checks: a hook gives one.
func both(a, b *walOutput) *walOutput {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	join := func(x, y string) string { return strings.TrimSpace(x + "\n\n" + y) }
	out := &walOutput{Decision: a.Decision, Reason: join(a.Reason, b.Reason), SystemMessage: join(a.SystemMessage, b.SystemMessage)}
	if out.Decision == "" {
		out.Decision = b.Decision
	}
	return out
}
