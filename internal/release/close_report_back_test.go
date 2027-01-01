package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// A back on a report is about that report: the commit keeps its ok.
func TestOKOf_AReportBackIsAboutNoCommit(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	ok, back := Verdict{OK: true, SHA: sha, At: at(1)}, Verdict{At: at(2), Report: bson.NewObjectID()}
	f := &CloseFacts{Verdicts: []Verdict{ok, back}}
	assert.NotNil(t, f.okOf(lastCommit{sha: sha}))
}
