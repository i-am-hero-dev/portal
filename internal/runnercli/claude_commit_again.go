package runnercli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// taskDataLine starts the part of a review's prompt that the task's people wrote
// (codexPrompt).
const taskDataLine = "Task data (including done criteria)\n"

// freshReviewFile puts the task data that the hub sent with a relaunch into the
// prompt file of a hosted Claude review, in place of the one of its first launch: the
// hub builds it again from the task as it is now. The hub's part above it stays, as
// the checkout made it. Other runs have no such file.
func freshReviewFile(work string, r *proto.Run) error {
	if r.ReviewModel == "" || r.ReviewCommit == "" || work == "" {
		return nil
	}
	path := filepath.Join(work, model.ReviewPromptFile)
	old, err := os.ReadFile(path) //nolint:gosec // the folder of this run, under the runner's data
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read what the review asks for: %w", err)
	}
	hub, _, found := strings.Cut(string(old), taskDataLine)
	if !found {
		return nil
	}
	data := taskDataLine + r.TaskKey + " " + r.Title + "\n" + r.TaskData
	if err = os.WriteFile(path, []byte(hub+data), 0o600); err != nil {
		return fmt.Errorf("write what the review asks for: %w", err)
	}
	return nil
}
