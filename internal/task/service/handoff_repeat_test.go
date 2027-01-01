package service

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

type saidVerdicts []*model.Comment

func (v saidVerdicts) FindReviewVerdicts(context.Context, []bson.ObjectID) ([]*model.Comment, error) {
	return slices.Clone(v), nil
}
func (saidVerdicts) SetReviewSHA(context.Context, bson.ObjectID, string) error { return nil }

// A back with only the first digits of the commit, or with none, ends the ok before it for
// the close. So start_review must not refuse a reviewer because of that ok, or nothing can free the close.
func TestRefusing_ABackByFirstDigits(t *testing.T) {
	a, other := strings.Repeat("a", 40), strings.Repeat("b", 40)
	at := func(minute int) time.Time { return time.Date(2026, 12, 28, 18, minute, 0, 0, time.UTC) }
	said := func(minute int, verdict, sha string) *model.Comment {
		return &model.Comment{ID: bson.NewObjectID(), AuthorID: "t#codex-1", CreatedAt: at(minute), Review: &model.Review{Verdict: verdict, SHA: sha}}
	}
	late := said(5, model.ReviewBack, "")
	late.Review.Late, late.Review.TakesBack = true, a[:8]
	ok, covering := said(3, model.ReviewOK, a), said(3, model.ReviewOK, other)
	for name, tc := range map[string]struct {
		said    []*model.Comment
		refuses *model.Comment
		other   bool // the back is about other work, which holds the close by itself
	}{
		"after the ok":                            {[]*model.Comment{ok, said(5, model.ReviewBack, a[:8])}, nil, false},
		"39 digits":                               {[]*model.Comment{ok, said(5, model.ReviewBack, a[:39])}, nil, false},
		"in the millisecond of the ok":            {[]*model.Comment{ok, said(3, model.ReviewBack, a[:8])}, nil, false},
		"the same, read the other way":            {[]*model.Comment{said(3, model.ReviewBack, a[:8]), ok}, nil, false},
		"no commit at all":                        {[]*model.Comment{ok, said(5, model.ReviewBack, "")}, nil, false},
		"no commit, in the millisecond of the ok": {[]*model.Comment{said(3, model.ReviewBack, ""), ok}, nil, false},
		"no commit, before the ok":                {[]*model.Comment{said(1, model.ReviewBack, ""), ok}, ok, false},
		"before the ok":                           {[]*model.Comment{said(1, model.ReviewBack, a[:8]), ok}, ok, false},
		"about a commit that begins otherwise":    {[]*model.Comment{ok, said(5, model.ReviewBack, other[:8])}, ok, true},
		"a late one":                              {[]*model.Comment{ok, late}, ok, false},
		"no ok at all":                            {[]*model.Comment{said(5, model.ReviewBack, a[:8])}, nil, false},
		"an ok that covers the commit":            {[]*model.Comment{covering, said(5, model.ReviewBack, other[:8])}, nil, false},
		"the same, about the commit":              {[]*model.Comment{covering, said(5, model.ReviewBack, a[:8])}, nil, false},
		"an ok that covers it, no back":           {[]*model.Comment{covering}, covering, false},
	} {
		for _, who := range []struct{ codex, needed bool }{{false, false}, {true, false}, {true, true}} {
			s := &HandoffService{verdicts: saidVerdicts(tc.said)}
			last, err := s.refusing(context.Background(), &model.Task{}, &task.ReviewStartInput{
				ByCodex:     who.codex,
				CodexNeeded: func(context.Context) (bool, time.Time, error) { return who.needed, time.Time{}, nil },
				Covers:      func(_ context.Context, sha string) (bool, error) { return sha == other, nil },
			}, a)
			require.NoError(t, err, name)
			assert.Equal(t, tc.refuses, last, "%s, %+v", name, who)
		}
		// The close goes by the same rule: it is held whenever the ok on the commit ended.
		if slices.Contains(tc.said, ok) && !tc.other {
			answer := model.OKAnswers(tc.said, &model.EndedReview{SHA: a, Started: at(0), Ended: at(1), CodexOnly: true, Beside: func(string) bool { return false }})
			assert.Equal(t, tc.refuses, answer, "the close: %s", name)
		}
	}
}
