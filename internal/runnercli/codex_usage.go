package runnercli

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/codexrollout"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/llmprice"
)

// codexUsageWait is how long the end of a turn may take to reach Codex's file
// after Codex reported it. It is there within milliseconds.
const codexUsageWait = 3 * time.Second

// codexTurn is what a hosted Codex session used, with its subagents: all its turns
// as they are in the files, or one of them (see since).
type codexTurn struct {
	models  []model.StepModel
	usd     float64
	main    string // the model of the thread itself
	partial bool   // usd leaves something out
}

// readCodexTurn takes the numbers from Codex's own files: its protocol reports no
// price. Each request is priced by itself, because a long prompt costs more.
func readCodexTurn(ctx context.Context, sessions, thread string, wait time.Duration) (codexTurn, error) {
	var out codexTurn
	if thread == "" {
		return out, errors.New("no Codex thread")
	}
	reader := codexrollout.Reader{Files: codexrollout.Files{Dir: sessions}}
	var got codexrollout.Thread
	for end := time.After(wait); ; {
		var err error
		if got, err = reader.Thread(thread); err != nil {
			return out, err
		}
		if got.Over {
			break
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(50 * time.Millisecond):
			continue
		case <-end:
		}
		break
	}
	if len(got.Requests) == 0 {
		return out, errors.New("no request in the Codex files")
	}
	out.partial = !got.Over || got.Aborted
	for i := range got.Requests {
		q := &got.Requests[i]
		usd, priced := llmprice.Cost(q.Model, false, llmprice.Tokens{In: q.In, Out: q.Out, CacheRead: q.CacheRead, Cache5m: q.Cache5m})
		out.partial = out.partial || !priced
		if !q.Sidechain {
			out.main = q.Model
		}
		out.models = model.AddModels(out.models, []model.StepModel{{
			Model: cmp.Or(q.Model, "unknown"), In: q.In, Out: q.Out, CacheRead: q.CacheRead, CacheWrite: q.Cache5m, USD: usd,
		}})
	}
	out.usd = model.SumUSD(out.models)
	return out, nil
}

// since is what came on top of the tokens that were counted before.
func (u codexTurn) since(counted []model.StepModel) codexTurn {
	out := codexTurn{main: u.main, partial: u.partial}
	for _, m := range u.models {
		for _, c := range counted {
			if c.Model == m.Model {
				m.In, m.Out, m.CacheRead, m.CacheWrite, m.USD = m.In-c.In, m.Out-c.Out, m.CacheRead-c.CacheRead, m.CacheWrite-c.CacheWrite, max(0, m.USD-c.USD)
			}
		}
		if m.In > 0 || m.Out > 0 || m.CacheRead > 0 || m.CacheWrite > 0 {
			out.models = append(out.models, m)
		}
	}
	out.usd = model.SumUSD(out.models)
	return out
}

// put adds the turn to the batch that closes it. The event belongs to the host
// log, so a changed copy is returned.
func (u *codexTurn) put(b *proto.SessionBatch, e *agent.Event) *agent.Event {
	b.Usage, b.CostPartial = u.models, u.partial
	if e.Turn == nil {
		return e
	}
	out, turn := *e, *e.Turn
	turn.CostUSD, turn.Model = u.usd, u.main
	out.Turn = &turn
	return &out
}
