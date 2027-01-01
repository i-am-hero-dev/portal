package mcpserver_test

import (
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// answerTo matches the request of the last attempt of rec.
func answerTo(rec *reaction.Record) any {
	return mock.MatchedBy(func(q *reaction.Request) bool { return q.Record.ID == rec.ID && q.ID == rec.Last().RunID })
}

// saysOf matches a verdict that was asked for sha.
func saysOf(verdict, sha string) any {
	return mock.MatchedBy(func(v *taskmodel.Review) bool { return v.Verdict == verdict && v.AskedSHA == sha })
}
