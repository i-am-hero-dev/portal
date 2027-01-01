package refresh_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/utc"
)

// noTagger is GitHub that must not be asked for a tag.
func noTagger(t *testing.T) *releasemocks.Tagger { return releasemocks.NewTagger(t) }

// tagger is GitHub that is asked for one tag of the commit.
func tagger(t *testing.T, letter string, again bool, err error) *releasemocks.Tagger {
	m := releasemocks.NewTagger(t)
	m.EXPECT().TagRelease(mock.Anything, "alice", project, "acme/app", sha(letter), again).Return(err).Once()
	return m
}

// taggerBy is GitHub that gh stands for.
func taggerBy(t *testing.T, gh func(context.Context, string, bson.ObjectID, string, string, bool) error) *releasemocks.Tagger {
	m := releasemocks.NewTagger(t)
	m.EXPECT().TagRelease(mock.Anything, "alice", project, "acme/app", mock.Anything, mock.Anything).RunAndReturn(gh).Maybe()
	return m
}

// at is a kept step of the commit that ended that long ago.
func at(name, letter string, ago time.Duration, failed bool) model.Step {
	when := utc.Now().Add(-ago)
	s := model.Step{ProjectID: project, SHA: sha(letter), Name: name, Failed: failed, Conclusion: "success", At: when, SeenAt: when}
	if failed {
		s.Conclusion = "failure"
	}
	return s
}

// ofA is what is kept of the commit a.
func ofA(steps ...model.Step) kept { return kept{of: map[string][]model.Step{sha("a"): steps}} }

// reviewed is main with the reviewed commit a.
func reviewed() (records, *mainBranch) {
	r, gh := released(ok("DEMO-1", "a"))
	gh.add("a", "feat: export (DEMO-1)")
	return r, gh
}
