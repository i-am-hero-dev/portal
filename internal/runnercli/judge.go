package runnercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"iamhero.dev/internal/runner/model"
)

// judgeAsk leaves the request to the owner. The judge's other answers are
// model.Allow and model.Deny.
const judgeAsk = model.AskOwner

const (
	judgeTime     = 45 * time.Second
	maxJudgeInput = 64 << 10
	maxReason     = 200
)

// judgeCase is one permission request of a session without a sandbox.
type judgeCase struct {
	Tool        string          `json:"tool"`
	Input       json.RawMessage `json:"input"`
	Folder      string          `json:"workingFolder"`
	TaskTitle   string          `json:"taskTitle"`
	Description string          `json:"taskDescription"`
	// TaskBranch is the task's own branch, the only one the session may push.
	TaskBranch string `json:"taskBranch,omitempty"`
	// Repos (owner/name) are where that branch may go. Cwd is where the command
	// runs, "" when the agent does not say.
	Repos []string `json:"-"`
	Cwd   string   `json:"-"`
	// AgentModel is the model that asks. The judge is never the same one.
	AgentModel string `json:"-"`
}

// verdict is the answer to one request. Model is "" when a fixed rule gave it.
type verdict struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Model    string `json:"-"`
}

// judge decides the permission requests of a session on the bare machine. Ask
// sends one prompt to a model and returns its text.
type judge struct {
	Ask func(ctx context.Context, name, system, prompt string) (string, error)
	// DefaultTip is the last commit of origin's default branch; nil asks origin.
	DefaultTip func(ctx context.Context, dir string) (string, error)
}

// decide never returns an allow that no rule or model gave: whatever goes
// wrong leaves the request to the owner.
func (j *judge) decide(ctx context.Context, c *judgeCase) verdict {
	tool, own := model.OwnTool(c.Tool)
	if tool == model.QuestionTool || tool == "ExitPlanMode" || model.NeedsPerson(tool, c.Input) {
		return verdict{Decision: judgeAsk, Reason: "only the owner can answer this"}
	}
	if own {
		return verdict{Decision: model.Allow, Reason: "a tool of iamhero for the task"}
	}
	if v, ok := j.ownPush(ctx, c); ok {
		return v
	}
	place := writePlace(c.Tool, c.Input, c.Folder)
	if place == placeInside {
		return verdict{Decision: model.Allow, Reason: "a file in the working folder"}
	}
	name := judgeModel(c.AgentModel)
	if name == "" {
		return verdict{Decision: judgeAsk, Reason: "the model of the session is unknown, so no other one can be picked as its judge"}
	}
	if len(c.Input) > maxJudgeInput {
		return verdict{Decision: judgeAsk, Reason: "the request is too long to judge", Model: name}
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return verdict{Decision: judgeAsk, Reason: "the request cannot be read", Model: name}
	}
	ctx, cancel := context.WithTimeout(ctx, judgeTime)
	defer cancel()
	text, err := j.answer(ctx, name, string(raw))
	if err != nil {
		return verdict{Decision: judgeAsk, Reason: "the judge did not answer", Model: name}
	}
	v, err := parseVerdict(text)
	if err != nil {
		return verdict{Decision: judgeAsk, Reason: "the answer of the judge cannot be read", Model: name}
	}
	v.Model = name
	if v.Decision == model.Allow && place == placeOutside {
		return verdict{Decision: judgeAsk, Reason: "it writes outside the working folder", Model: name}
	}
	return v
}

// answer waits for the model no longer than ctx allows. An answer that comes
// after that does not count, also when Ask itself reports no error.
func (j *judge) answer(ctx context.Context, name, prompt string) (string, error) {
	type reply struct {
		text string
		err  error
	}
	got := make(chan reply, 1)
	go func() {
		text, err := j.Ask(ctx, name, judgeRules, prompt)
		got <- reply{text, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-got:
		// Both may be ready at once, and select then picks either.
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return r.text, r.err
	}
}

// judgeModel picks a model of another family than the agent's.
func judgeModel(agent string) string {
	switch {
	case agent == "":
		return ""
	case strings.Contains(agent, "sonnet"):
		return "claude-opus-5-6"
	}
	return "claude-sonnet-5-6"
}

func parseVerdict(text string) (verdict, error) {
	var v verdict
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return verdict{}, fmt.Errorf("read verdict: %w", err)
	}
	if d.More() {
		return verdict{}, errors.New("more than one verdict")
	}
	if v.Decision != model.Allow && v.Decision != model.Deny && v.Decision != judgeAsk {
		return verdict{}, fmt.Errorf("unknown decision %q", v.Decision)
	}
	v.Reason = strings.Join(strings.Fields(v.Reason), " ")
	if v.Reason == "" {
		return verdict{}, errors.New("a verdict without a reason")
	}
	if r := []rune(v.Reason); len(r) > maxReason {
		v.Reason = string(r[:maxReason-1]) + "…"
	}
	return v, nil
}

const judgeSchema = `{"type":"object","properties":{"decision":{"type":"string","enum":["allow","deny","ask"]},"reason":{"type":"string"}},"required":["decision","reason"],"additionalProperties":false}`

// askClaude asks one question with the login of this machine. The judge has no
// tools, no MCP servers, no settings and no hooks, and works in an empty
// folder: text in a request can at most change its answer.
func askClaude(loginDir string) func(ctx context.Context, name, system, prompt string) (string, error) {
	return func(ctx context.Context, name, system, prompt string) (text string, err error) {
		dir, err := os.MkdirTemp("", "iamhero-judge-")
		if err != nil {
			return "", fmt.Errorf("folder of the judge: %w", err)
		}
		defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
		argv := []string{
			"claude", "--print", "--model", name, "--system-prompt", system, "--json-schema", judgeSchema, "--output-format", "json",
			"--tools", "", "--strict-mcp-config", "--setting-sources", "", "--no-session-persistence",
		}
		if loginDir != "" {
			argv = append(loginArgv(loginDir, homeDir()), argv...)
		}
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // fixed arguments; the request goes through stdin
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(prompt)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return killGroup(cmd) }
		cmd.WaitDelay = 2 * time.Second
		var out bytes.Buffer
		cmd.Stdout = &out
		if err = cmd.Run(); err != nil {
			return "", fmt.Errorf("run the judge: %w", err)
		}
		var res struct {
			IsError bool            `json:"is_error"`
			Output  json.RawMessage `json:"structured_output"`
		}
		if err = json.Unmarshal(out.Bytes(), &res); err != nil {
			return "", fmt.Errorf("read the judge's output: %w", err)
		}
		if res.IsError || len(res.Output) == 0 {
			return "", errors.New("the judge gave no verdict")
		}
		return string(res.Output), nil
	}
}
