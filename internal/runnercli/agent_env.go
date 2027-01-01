package runnercli

// agentEnv is the environment the sandbox gives the agent. A function of its
// own so the log masker reads the same list.
func agentEnv(configDir string) []string {
	return []string{
		"CLAUDE_CONFIG_DIR=" + configDir,
		"GIT_AUTHOR_NAME=iamhero agent", "GIT_AUTHOR_EMAIL=agent@iamhero.dev",
		"GIT_COMMITTER_NAME=iamhero agent", "GIT_COMMITTER_EMAIL=agent@iamhero.dev",
	}
}

// orchestratorCache keeps what is the same in every run of an orchestrator, its
// tools and rules, in the model's cache for an hour: a run is short and the next
// one can come many minutes later. What the run itself reads stays 5 minutes,
// because an hour costs more to write and no other run asks for it.
var orchestratorCache = []string{"CLAUDE_CODE_PROMPT_CACHE_TTL=1h", "CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL=5m"}

// stayingCache is the same for a session that stays: its next turn comes minutes
// later and reads the whole conversation again, so that is kept for an hour too.
// The conversation is summed up at compactAt tokens: a longer one costs more in
// every turn than the summary saves.
var stayingCache = []string{"CLAUDE_CODE_PROMPT_CACHE_TTL=1h", "CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL=1h", "CLAUDE_CODE_AUTO_COMPACT_WINDOW=" + compactAt}

const compactAt = "120000"

// orchestratorTools gives an orchestrator all its tools with the first request. Claude Code
// can load them on demand, and then it adds a placeholder tool, also when there is none to
// load. With it the model makes more first calls that are empty and under a name that does
// not exist: 25 of 120 trial runs, and 20 of 280 without it.
const orchestratorTools = "ENABLE_TOOL_SEARCH=false"

// agentName is the sandbox name: per run, so each run has its own gateway
// holding only its own token. The hooks get it as IAMHERO_RUN and name their
// services after it. It holds the whole id: the ids that one hub makes in the
// same second differ only at the end.
func agentName(runID string) string { return "iamhero-" + runID }

// shortAgentName is the name a runner before 2026-12-25 gave, from the start of
// the id only. What it left behind is still found and removed by it.
func shortAgentName(runID string) string { return "iamhero-" + runID[:12] }

// isAgentName reports whether a sandbox label is the run's.
func isAgentName(label, runID string) bool {
	return label == agentName(runID) || label == shortAgentName(runID)
}
