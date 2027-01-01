package views

import (
	"fmt"

	"iamhero.dev/internal/runner/model"
)

// stepClass colours a step by status: the accent marks the one running,
// red a failed pass, the rest stays plain.
func stepClass(status string) string {
	switch status {
	case model.StepRunning:
		return "t-run-step-now"
	case model.StepFailed:
		return "t-run-step-bad"
	default:
		return ""
	}
}

// stepText is the short outcome after the name: the result, or "running".
func stepText(s model.RunStep) string {
	if s.Status == model.StepRunning {
		return "running"
	}
	if s.Result != "" {
		return s.Result
	}
	return s.Status
}

// stepTitle is the hover text: status and how long the pass took.
func stepTitle(s model.RunStep) string {
	if s.EndedAt == nil {
		return fmt.Sprintf("%s try %d · %s since %s UTC", s.Name, s.Try, s.Status, s.StartedAt.Format("15:04:05"))
	}
	return fmt.Sprintf("%s try %d · %s · took %s", s.Name, s.Try, s.Status, s.EndedAt.Sub(s.StartedAt).Round(1e9))
}
