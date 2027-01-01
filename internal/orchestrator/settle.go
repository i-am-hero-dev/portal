package orchestrator

import (
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// ErrNotThisSession: this session may not have the task, another one may.
var ErrNotThisSession = errx.Conflict("the task goes to another session")

// SettleOnly makes u the step to settle the text that the reading sent back, nil leaves it
// as it is. The step has a Verdict of its own: one for each back and each state of the
// task, so also after an edit that was undone.
func (u *UnheldBack) SettleOnly(reading *bson.ObjectID) {
	if u.Settle = reading; reading != nil {
		u.Verdict = stableID(*reading, "settle", u.At.UTC().Format(time.RFC3339Nano), strconv.FormatInt(u.Task.Rev, 10))
	}
}
