package runnercli

import (
	"encoding/json"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/secretmark"
)

func TestRuleDecision(t *testing.T) {
	rules := []string{"deny Bash(rm *)", "allow Bash(git status*)", "allow Bash(ls*)", "allow *"}
	bash := func(cmd string) *agent.Approval {
		raw, err := json.Marshal(map[string]string{"command": cmd})
		require.NoError(t, err)
		return &agent.Approval{Tool: "Bash", Input: raw}
	}
	for name, tc := range map[string]struct {
		rules []string
		call  *agent.Approval
		rule  string
		allow bool
	}{
		"allowed":                                {rules[:3], bash("git status -s"), "allow Bash(git status*)", true},
		"denied":                                 {rules[:3], bash("rm -rf x"), "deny Bash(rm *)", false},
		"deny inside a chain":                    {rules[:3], bash("git status && rm -rf x"), "deny Bash(rm *)", false},
		"no rule: a person":                      {rules[:3], bash("make deploy"), "", false},
		"hidden second command":                  {rules[1:3], bash("git status; make deploy"), "", false},
		"substitution: a person":                 {rules[1:3], bash("git status $(make deploy)"), "", false},
		"first match wins":                       {rules, bash("make deploy"), "allow *", true},
		"a question: a person":                   {rules, &agent.Approval{Tool: model.QuestionTool, Input: json.RawMessage(`{}`)}, "", false},
		"a broken rule: a person":                {[]string{"allow Bash(ls"}, bash("ls"), "", false},
		"a broken deny stops the allow after it": {[]string{"deny Bash(ls", "allow *"}, bash("ls"), "", false},
		"a rule before the broken one counts":    {[]string{"allow Bash(ls*)", "deny Bash("}, bash("ls"), "allow Bash(ls*)", true},
	} {
		t.Run(name, func(t *testing.T) {
			rule, allow, ok := ruleDecision(t.Context(), tc.rules, tc.call)
			require.Equal(t, tc.rule, rule)
			require.Equal(t, tc.allow, allow)
			require.Equal(t, tc.rule != "", ok)
		})
	}
}

func TestMaskEventInEveryField(t *testing.T) {
	const secret = "planted/secret+value=="
	e := &agent.Event{Kind: agent.EventApproval, Seq: 3, Text: "x " + secret, Err: secret, Approval: &agent.Approval{ID: "r1", Tool: "Bash", Description: secret, Input: json.RawMessage(`{"command":"echo ` + secret + `"}`)}}
	marks, err := secretmark.New(secret, "short")
	require.NoError(t, err)
	got, err := maskEvent(e, marks)
	require.NoError(t, err)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(raw), secret)
	require.Equal(t, "r1", got.Approval.ID)
	require.EqualValues(t, 3, got.Seq)
}

func TestRuleDecision_OwnToolsRule(t *testing.T) {
	rules := (&model.Run{Orchestration: model.Orchestration{Slot: "executor-1"}}).RulesWith([]string{"deny mcp__iamhero__delete_page"})
	for tool, want := range map[string]string{
		"mcp__iamhero__get_task": "allow", "mcp__iamhero__ask_owner": "allow", "mcp__iamhero__delete_page": "deny",
		"mcp__iamhero__hold_commit": "", "mcp__iamhero__create_task": "", "mcp__iamhero__delete_attachment": "", "mcp__iamhero__wal_append": "",
		"Bash": "", "WebFetch": "", "mcp__iamhero2__get_task": "", "mcp__other__iamhero__x": "",
	} {
		_, allow, ok := ruleDecision(t.Context(), rules, &agent.Approval{Tool: tool, Input: []byte(`{}`)})
		got := ""
		if ok {
			got = map[bool]string{true: "allow", false: "deny"}[allow]
		}
		require.Equal(t, want, got, tool)
	}
}

func TestRuleDecision_OwnTools_NoAnswerForTheOwner(t *testing.T) {
	own := (&model.Run{Orchestration: model.Orchestration{Slot: "executor-1"}}).RulesWith(nil)
	for input, want := range map[string]bool{
		`{"questions":[{"text":"Blue?"}]}`:                                                                    true,
		`{"questions":[{"text":"Blue?","answer":""}]}`:                                                        true,
		`{"questions":[{"text":"Blue?"},{"text":"Now?","answer":"Yes"}]}`:                                     false,
		`{"questions":[{"text":"Blue?","ANSWER":"Yes"}]}`:                                                     false,
		`{"questions":[{"text":"Blue?","answer":"Yes","positions":[{"comment_id":"a"},{"comment_id":"b"}]}]}`: true,
		`{"questions":[{"text":"Blue?","answer":"Yes","positions":[]}]}`:                                      false,
		`{"questions":[{"text":"Blue?","answer":"Yes","positions":[{},{}],"Positions":[]}]}`:                  false,
		`{"questions":"Yes"}`: false,
	} {
		for name, rules := range map[string][]string{"own": own, "project": {"allow mcp__iamhero__*"}} {
			_, allow, _ := ruleDecision(t.Context(), rules, &agent.Approval{Tool: "mcp__iamhero__ask_owner", Input: []byte(input)})
			require.Equal(t, want, allow, name+" "+input)
		}
	}
}

func TestRuleDecision_ADeniedServerIsDeniedWhole(t *testing.T) {
	rules := (&model.Run{Orchestration: model.Orchestration{Slot: "executor-1"}}).RulesWith([]string{"deny mcp__iamhero"})
	rule, allow, ok := ruleDecision(t.Context(), rules, &agent.Approval{Tool: "mcp__iamhero__get_task", Input: []byte(`{}`)})
	require.True(t, ok)
	require.False(t, allow)
	require.Equal(t, "deny mcp__iamhero", rule)
	_, _, ok = ruleDecision(t.Context(), []string{"allow mcp__acme"}, &agent.Approval{Tool: "mcp__acme__x", Input: []byte(`{}`)})
	require.False(t, ok, "an allow is not made wider")
}
