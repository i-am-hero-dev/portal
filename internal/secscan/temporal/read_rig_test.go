package temporal

import (
	"context"
	"strings"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	llmmocks "iamhero.dev/internal/llm/mocks"
	llmmodel "iamhero.dev/internal/llm/model"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/service"
	"iamhero.dev/pkg/errx"
)

const (
	opus, sonnet, fable = "claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2"
	nothing             = `{"points":[]}`
)

// asked is what the models were asked, and who wrote the commits.
type asked struct {
	llm       *llmmocks.Client
	models    map[string][]string // who wrote a commit
	noAuthors error
	calls     []string // the commit and the model
	texts     []string
}

// question declares that a model is asked about a commit; then happens before it answers.
func (r *rig) question(c, by string, then func()) *llmmocks.Client_Complete_Call {
	about := mock.MatchedBy(func(req *llmmodel.CompletionRequest) bool {
		_, after, _ := strings.Cut(req.Messages[0].Content, "commit-") // a pushed line names its commit
		return req.AnthropicModel == by && strings.HasPrefix(after, c)
	})
	call := r.asked.llm.EXPECT().Complete(mock.Anything, about)
	call.Run(func(_ context.Context, req *llmmodel.CompletionRequest) {
		r.asked.calls = append(r.asked.calls, c+" "+req.AnthropicModel)
		r.asked.texts = append(r.asked.texts, req.Messages[0].Content)
		if then != nil {
			then()
		}
	})
	return call
}

func reply(say, by string) *llmmodel.CompletionResponse {
	return &llmmodel.CompletionResponse{Content: say, Model: by, Usage: llmmodel.Usage{InputTokens: 100_000, OutputTokens: 5_000}}
}

// says declares the answers of a model about a commit, one for each question, in order.
func (r *rig) says(c, by string, answers ...string) {
	for _, say := range answers {
		r.question(c, by, nil).Return(reply(say, by), nil).Once()
	}
}

// fails declares that this many questions about a commit get no answer.
func (r *rig) fails(c, by string, times int, err error) {
	r.question(c, by, nil).Return(nil, err).Times(times)
}

func (r *rig) reader() *service.Reader {
	return &service.Reader{
		Scanner: r.scans, Reads: r.reads, LLM: r.asked.llm, Pick: reaction.IndependentClaude,
		Authors: func(_ context.Context, _, s string) ([]string, error) {
			if r.asked.noAuthors != nil {
				return nil, r.asked.noAuthors
			}
			if wrote := r.asked.models[s[:1]]; len(wrote) > 0 {
				return wrote, nil
			}
			return nil, secscan.ErrAuthorUnknown
		},
		MayRead: func(context.Context, bson.ObjectID) error {
			if r.allow > 0 && len(r.asked.calls) >= r.allow {
				return errx.Conflict("reviews stopped")
			}
			return nil
		},
	}
}

// wrote pushes a commit to shop that these models wrote; nobody knows without one.
func (r *rig) wrote(c string, models ...string) {
	r.push(shop, c, "x := 1 // commit-"+c)
	r.asked.models[c] = models
}

func (r *rig) why(res *model.Result) string {
	r.t.Helper()
	require.NotNil(r.t, res.Read)
	require.Len(r.t, res.Read.Problems, 1)
	return res.Read.Problems[0].Why
}
