package mcpserver

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noTools are words with an underscore in the texts of an orchestrator run that are no
// tool at all.
var noTools = []string{
	"merge_pr", "back_to", "claim_waits_for", "comment_id", "failed_commit", "follow_ups", "from_session_id", "lift_hold", "measure_only", "no_architect", "no_longer_needed", "no_task", "not_followed", "not_reviewed", "not_run",
	"owner_hands", "project_key", "review_back", "review_id", "scenario_answers", "session_id", "task_key", "task_keys", "ttl_minutes", "with_dependencies",
}

var (
	fullName = regexp.MustCompile(`mcp__iamhero__([A-Za-z0-9_-]*)`)
	bareName = regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`)
)

// foreignTools returns the tools that text names and an orchestrator run does not have,
// and how many tools it names. After the prefix of the server every name counts, also one
// of a single word; without it only a word with an underscore can be told from prose.
func foreignTools(text string) (foreign []string, named int) {
	var names []string
	for _, m := range fullName.FindAllStringSubmatch(text, -1) {
		names = append(names, m[1])
	}
	for _, w := range bareName.FindAllString(fullName.ReplaceAllString(text, " "), -1) {
		if !slices.Contains(noTools, w) {
			names = append(names, w)
		}
	}
	for _, name := range names {
		if _, ok := orchestratorTools[name]; !ok {
			foreign = append(foreign, name)
		}
	}
	return foreign, len(names)
}

func TestForeignTools(t *testing.T) {
	for text, want := range map[string][]string{
		"call `mcp__iamhero__get_task`, then mcp__iamhero__guide.": nil,
		"read the `task_key` and call `get_task`":                  nil,
		"call mcp__iamhero__placeholder":                           {"placeholder"},
		"call mcp__iamhero__get_task_placeholder":                  {"get_task_placeholder"},
		"call mcp__iamhero__task_key":                              {"task_key"}, // a field is no tool
		"call mcp__iamhero__get_task2":                             {"get_task2"},
		"call mcp__iamhero__ now":                                  {""},
		"post it with `review_task` or `report_progress`":          {"review_task", "report_progress"},
	} {
		foreign, _ := foreignTools(text)
		assert.Equal(t, want, foreign, text)
	}
}

// A tool that the rules or the message of a run name exists, and the run may call it.
func TestOrchestratorPrompt_NamesOnlyToolsOfTheRun(t *testing.T) {
	const dir = "../orchestrator/service/"
	rules, err := os.ReadFile(dir + "rules.md")
	require.NoError(t, err)
	texts := map[string]string{"rules.md": string(rules)}
	for _, name := range []string{"prompt.go", "wake_line.go", "wake_failed.go", "wake_text.go", "../storage/unclosed.go"} {
		file, perr := parser.ParseFile(token.NewFileSet(), dir+name, nil, parser.SkipObjectResolution)
		require.NoError(t, perr)
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				text, uerr := strconv.Unquote(lit.Value)
				require.NoError(t, uerr)
				texts[name] += text + "\n"
			}
			return true
		})
	}
	offered, named := toolNames(t), 0
	for _, field := range noTools {
		assert.NotContains(t, offered, field, "it is a tool")
	}
	for name, text := range texts {
		foreign, n := foreignTools(text)
		assert.Empty(t, foreign, "%s names tools that a run does not have", name)
		named += n
	}
	assert.Greater(t, named, 30, "the texts were read")
}
