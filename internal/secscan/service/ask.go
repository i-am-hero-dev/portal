package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	llmmodel "iamhero.dev/internal/llm/model"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/modelread"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/llmprice"
	"iamhero.dev/pkg/logctx"
)

const (
	// answers is how many times a model is asked for a valid answer about one part, in all scans.
	answers = 3
	// maxAnswer caps an answer, in tokens. One that is cut off is no valid JSON.
	maxAnswer = 8000

	noAnswer = "the model gave no valid answer"
)

// answer returns what a valid answer about one part found. Every answer is noted with its
// price, and before every question the scan and the money are asked. tried is how many
// useless answers this model gave about the part before, also in an earlier scan.
func (r *Reader) answer(
	ctx context.Context, projectID bson.ObjectID, a *secscan.ReadInput, reader string, part *modelread.Part, tried int,
	findings func([]modelread.Point) []model.Finding, out *secscan.ReadResult,
) ([]model.Finding, error) {
	msgs := []llmmodel.Message{{Role: llmmodel.RoleUser, Content: part.Prompt()}}
	log := logctx.L(ctx, r.Scanner.Logger).With(zap.String("repo", a.Repo), zap.String("sha", a.SHA), zap.String("model", reader))
	for range answers - tried {
		why, err := r.stop(ctx, projectID, a)
		if err != nil {
			return nil, err
		}
		if why != "" {
			out.Why, out.Stop = why, true
			return nil, nil
		}
		resp, err := r.LLM.Complete(ctx, &llmmodel.CompletionRequest{AnthropicModel: reader, SystemPrompt: modelread.System(), Messages: msgs, MaxTokens: maxAnswer})
		if out.Why = refused(err); out.Why != "" {
			log.Warn("a model did not take a commit", zap.Error(err))
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("ask the model: %w", err)
		}
		out.Asked = true
		got := &model.Answer{Call: model.Call{At: r.Scanner.Now(), Model: reader}}
		used := llmprice.Tokens{In: resp.Usage.InputTokens, Out: resp.Usage.OutputTokens}
		var priced bool
		if got.Call.USD, priced = llmprice.Cost(reader, false, used); !priced {
			got.Call.Unpriced = used.In + used.Out
		}
		points, dropped, bad := modelread.Parse(resp.Content, part)
		if bad == nil {
			got.Part, got.Findings = part.ID, findings(points)
		} else {
			got.Bad = model.BadKey(part.ID, reader)
		}
		if err = r.Reads.Answered(ctx, projectID, a.Repo, a.SHA, got); err != nil {
			return nil, err
		}
		if bad == nil {
			if dropped > 0 {
				log.Warn("points of a model dropped: not about a line that it was shown", zap.Int("dropped", dropped))
			}
			return got.Findings, nil
		}
		log.Warn("answer of a model not valid", zap.Error(bad))
		if resp.Content != "" { // the API takes no empty message
			msgs = append(msgs, llmmodel.Message{Role: llmmodel.RoleAssistant, Content: resp.Content},
				llmmodel.Message{Role: llmmodel.RoleUser, Content: "That answer was refused: " + bad.Error() + ". Answer again with one valid JSON object."})
		}
	}
	out.Why = noAnswer
	return nil, nil
}

// stop says why nothing more may be read in this scan.
func (r *Reader) stop(ctx context.Context, projectID bson.ObjectID, a *secscan.ReadInput) (why string, err error) {
	scan, err := r.Scanner.Store.Get(ctx, projectID)
	if err != nil {
		return "", err
	}
	if !scan.ReadsOn() || scan.Offs != a.Offs || scan.ReadOffs != a.ReadOffs {
		return "it was turned off during the scan", nil
	}
	if scan.ReadCheckpoint(a.Repo) != a.From {
		return "somebody let the scan go on after these commits meanwhile", nil
	}
	err = r.MayRead(ctx, projectID)
	if xe := (*errx.Error)(nil); errors.As(err, &xe) && xe.Kind() == errx.KindConflict {
		return "the daily limit of reviews is used up; the next scan goes on", nil
	}
	return "", err
}

// refused says why the API will not take this question, however often it is asked now. Only
// the size is about the commit. The others can also be about the account or one model.
func refused(err error) string {
	var a *anthropicsdk.Error
	if !errors.As(err, &a) {
		return ""
	}
	switch a.StatusCode {
	case http.StatusRequestEntityTooLarge:
		return "it is too large for the model"
	case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound:
		return "the API of the models refused the question, the next scan tries again"
	}
	return ""
}
