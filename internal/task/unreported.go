package task

import (
	"fmt"
	"strings"

	"iamhero.dev/pkg/errx"
)

// UnreportedScenariosError refuses a hand-over to review while the latest
// report leaves some of the task's scenarios unanswered (HERO-142). It is a
// soft stop: the web asks to confirm and retries with
// UpdateInput.HandOverUnreported; an agent answers the scenarios or sends
// hand_over_anyway. It unwraps to a Conflict (409).
type UnreportedScenariosError struct {
	IDs []string
}

func (e *UnreportedScenariosError) Error() string {
	return fmt.Sprintf("%d scenario(s) not reported: %s", len(e.IDs), strings.Join(e.IDs, ", "))
}

// Unwrap makes errx see a Conflict.
func (e *UnreportedScenariosError) Unwrap() error { return errx.Conflict(e.Error()) }
