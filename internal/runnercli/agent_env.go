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

// agentName is the sandbox name: per run, so each run has its own gateway
// holding only its own token.
func agentName(runID string) string { return "iamhero-" + runID[:12] }
