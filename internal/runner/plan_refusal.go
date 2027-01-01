package runner

import (
	"errors"
	"strings"

	"iamhero.dev/pkg/errx"
)

// limitAdvice ends the plan's refusal at a full limit. "Remove one" says
// nothing about machines, so PlanRefusal puts its own advice there.
const limitAdvice = ": remove one or upgrade"

// PlanRefusal is the line a page shows when the plan refused one more machine;
// "" for any other error. The code stays valid, so the person can approve it
// again once there is a free place.
func PlanRefusal(err error) string {
	var de *errx.Error
	if !errors.As(err, &de) || de.Kind() != errx.KindForbidden {
		return ""
	}
	why, full := strings.CutSuffix(de.Error(), limitAdvice)
	if !full {
		return "Not approved: " + why + "."
	}
	return "Machine limit reached: " + why + ". Revoke a runner in Settings → Runners or change the plan, then enter this code again."
}
