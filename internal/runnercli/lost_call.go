package runnercli

import (
	_ "embed" // the hook of an orchestrator run
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed lost_call.mjs
var lostCallHook []byte

// lostCallTime is how many seconds the hook may take: it reads one file.
const lostCallTime = 20

// lostCallSettings writes the hook that asks an orchestrator for a call that Claude Code
// refused and that did not come again (lost_call.mjs), and returns the settings file with
// it. Like the settings of a recipe, dir is read-only for the agent. Without node in its
// box the turn ends as without the hook.
func lostCallSettings(dir string) (string, error) {
	hook, settings := filepath.Join(dir, "lost_call.mjs"), filepath.Join(dir, "run-settings.json")
	raw, err := json.Marshal(map[string]any{"hooks": map[string]any{"Stop": []any{map[string]any{"hooks": []any{
		map[string]any{"type": "command", "command": "node " + shellQuote(hook) + " stop", "timeout": lostCallTime},
	}}}}})
	if err != nil {
		return "", fmt.Errorf("settings of an orchestrator: %w", err)
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err = os.WriteFile(hook, lostCallHook, 0o600); err != nil {
		return "", fmt.Errorf("write the hook of an orchestrator: %w", err)
	}
	if err = os.WriteFile(settings, raw, 0o600); err != nil {
		return "", fmt.Errorf("write the settings of an orchestrator: %w", err)
	}
	return settings, nil
}
