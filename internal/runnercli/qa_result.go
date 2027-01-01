package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"go.uber.org/zap"

	qamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/runner/proto"
)

const (
	// maxCorrections is how often a walker may put right what the hub refused.
	maxCorrections = 2
	// qaPostAgain is the pause between two tries.
	qaPostAgain   = 5 * time.Second
	maxResultSize = 4 << 20
	resultFile    = "result.json"
)

// errRoundOver: the hub takes no result for this round any more. Nothing else is sent.
var errRoundOver = errors.New("the round is over")

// badResult is a result that the walker can put right; the text says what is wrong.
type badResult struct{ why string }

func (e *badResult) Error() string { return e.why }

// qaPoster takes the result of a walk; an optional interface as reviewPoster is.
type qaPoster interface {
	PostQAResult(ctx context.Context, runID string, body json.RawMessage) error
}

// PostQAResult sends the result of a QA run as the bytes it was given: a repeat after a
// lost answer has to be the same result.
func (c *Client) PostQAResult(ctx context.Context, runID string, body json.RawMessage) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathQAResultFmt, url.PathEscape(runID)), body, &none)
	if errors.Is(err, errNoContent) {
		return nil
	}
	return err
}

// send posts a result until the hub takes it or ends the run; until then a restart is put off.
// ctx or an answer tells that the hub ended the run. nil: the hub has it.
// *badResult: the walker can correct it. errRoundOver: no result counts any more.
func (w *qaWalk) send(ctx context.Context, res *qamodel.Result) error {
	body, err := json.Marshal(res)
	if err != nil {
		return fmt.Errorf("encode the result: %w", err)
	}
	pause := w.l.qaAgain
	if pause <= 0 {
		pause = qaPostAgain
	}
	pending := false
	defer func() {
		if pending {
			w.l.countFar(false)
		}
	}()
	for {
		err = w.hub.PostQAResult(ctx, w.r.ID, body)
		var said *HubError
		switch {
		case err == nil:
			return nil
		case runEnded(err), errors.Is(err, ErrRevoked):
			return errRoundOver
		case !errors.As(err, &said), said.Status >= http.StatusInternalServerError, said.Status == http.StatusTooManyRequests:
			// No answer: the hub may have it, or not. The same bytes are safe in both cases.
			w.log.Warn("the hub did not answer to the result, it is sent again", zap.Error(err))
			if !pending {
				pending = true
				w.l.countFar(true)
			}
			sleepCtx(ctx, pause)
			if ctx.Err() != nil {
				return fmt.Errorf("%w: the hub did not answer to the result: %w", errRoundOver, err)
			}
		case said.Status == http.StatusUnprocessableEntity:
			return &badResult{why: said.Error()}
		case said.Status == http.StatusConflict, said.Status == http.StatusNotFound: // the round, or the run
			return fmt.Errorf("%w: %s", errRoundOver, said.Error())
		default:
			return fmt.Errorf("the hub refused the result: %w", err)
		}
	}
}

// readResult reads what the walker wrote. The commit is what the app said, which the
// walker is not told; whether the app was walked at all is not the walker's to say.
func (w *qaWalk) readResult() (*qamodel.Result, error) {
	if err := w.app.used(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(w.app.desk)
	if err != nil {
		return nil, fmt.Errorf("open the desk: %w", err)
	}
	defer root.Close() //nolint:errcheck // only read
	raw, err := readHead(root, resultFile, maxResultSize+1)
	switch {
	case err != nil:
		return nil, &badResult{why: "there is no file " + resultFile}
	case len(raw) > maxResultSize:
		return nil, &badResult{why: resultFile + " is too large"}
	}
	var res qamodel.Result
	if err = json.Unmarshal(raw, &res); err != nil {
		return nil, &badResult{why: resultFile + " cannot be read: " + err.Error()}
	}
	res.NotRun, res.Commit = "", w.r.QA.SHA
	for i := range res.Findings {
		res.Findings[i].Key = "" // iamhero names a finding
	}
	return &res, nil
}

// deliver walks until the hub has a result: walk is called with "" and then with each
// thing that was wrong, at most maxCorrections times.
func (w *qaWalk) deliver(ctx context.Context, walk func(fix string) error) error {
	for fix, tries := "", 0; ; tries++ {
		if err := walk(fix); err != nil {
			return err
		}
		res, err := w.readResult()
		if err == nil {
			err = w.send(ctx, res)
		}
		var bad *badResult
		if !errors.As(err, &bad) {
			return err
		}
		if tries == maxCorrections {
			return fmt.Errorf("the walker's result was refused %d times, at last because: %w", tries+1, err)
		}
		w.log.Info("the walker's result has a fault", zap.String("why", bad.why))
		fix = bad.why
	}
}
