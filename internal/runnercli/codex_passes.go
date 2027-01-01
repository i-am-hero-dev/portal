package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

const (
	// maxPasses is how often one review looks for findings before its verdict.
	maxPasses = 4
	// maxPassesUSD ends the search too: a pass that begins below it may go over,
	// and the verdict comes on top.
	maxPassesUSD = 1.50
)

// reviewPasses is where the review of a commit stands. A reviewer left to itself stops after
// its first find, so the runner asks until a pass finds nothing new, and then for the verdict.
// It is kept in a file, because the runner may restart while a pass runs.
type reviewPasses struct {
	file string

	TaskKey  string
	SHA      string
	Code     string // the hub takes the verdict only with it; the reviewer gets it with the last message
	Measure  bool   // it was started for a measurement only, so it is not sent to look for more
	Round    int    // of the back it would give, 0 when not known
	Earlier  string // the commit of the back that this review follows up on, "" for a first one
	Findings []finding
	Passes   []pass
	// Asked: the verdict was asked for. Posted: the reviewer gave it, maybe unasked.
	// Reminded: it ended the turn without one and was asked once more.
	Asked, Posted, Reminded bool
	// Counted is what the hub has of the session's tokens: Codex's files hold the sum
	// of all turns, the hub adds up what each turn brings.
	Counted []model.StepModel
	// Turns is how many turns of the thread were taken, Next what is asked after the last of
	// them. Both are saved before Next is sent, see hostedCodex.endedTurn.
	Turns int
	Next  string

	again bool // the turn that ends now was taken before a restart, and Next was not sent
}

// pass is one look at the change.
type pass struct {
	New     int
	Changed int     // findings of earlier passes that it says more about
	Lost    bool    // an entry named an id that the list does not have, and no root cause
	Unread  bool    // its answer was not the list that was asked for
	USD     float64 // 0 = not known
}

func passesFile(data, run string) string { return filepath.Join(keeperBase(data, run), "review.json") }

func newReviewPasses(file string, r *proto.Run) *reviewPasses {
	l := &reviewPasses{file: file, TaskKey: r.TaskKey, SHA: r.ReviewCommit, Code: newUUID()[:8], Measure: r.ReviewMeasure, Round: r.ReviewRound}
	if r.ReviewEarlier != nil {
		l.Earlier = r.ReviewEarlier.SHA
	}
	return l
}

// loadPasses is nil for a session that reviews no commit.
func loadPasses(file string) (*reviewPasses, error) {
	raw, err := os.ReadFile(file) //nolint:gosec // a file of this runner
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil //nolint:nilnil // it has no passes
	}
	if err != nil {
		return nil, fmt.Errorf("read the passes of a review: %w", err)
	}
	l := &reviewPasses{file: file}
	if err = json.Unmarshal(raw, l); err != nil {
		return nil, fmt.Errorf("read the passes of a review: %w", err)
	}
	return l, nil
}

func (l *reviewPasses) save() error {
	raw, err := json.Marshal(l)
	if err != nil {
		return fmt.Errorf("save the passes of a review: %w", err)
	}
	// Renamed into place: a runner that dies here leaves the state before.
	if err = os.WriteFile(l.file+".new", raw, 0o600); err != nil {
		return fmt.Errorf("save the passes of a review: %w", err)
	}
	if err = os.Rename(l.file+".new", l.file); err != nil {
		return fmt.Errorf("save the passes of a review: %w", err)
	}
	return nil
}

// after takes the turn that ended, nil when nothing is known of it, and what it cost,
// and returns what to ask now, "" when the review is over.
func (l *reviewPasses) after(turn *agent.TurnResult, usd float64) string {
	switch {
	case l.again:
		l.again = false
	case turn == nil || turn.IsError:
		l.Next = l.cut(usd)
	default:
		l.Next = l.next(turn.Text, usd)
	}
	return l.Next
}

// next takes the answer that ended a turn, and what the turn cost, and returns
// what to ask now, "" when the review is over.
func (l *reviewPasses) next(answer string, usd float64) string {
	switch {
	case l.Posted, l.Reminded:
		return ""
	case l.Asked:
		l.Reminded = true
		return fmt.Sprintf(remindPrompt, l.TaskKey, l.Code)
	}
	found, ok := parseFindings(answer)
	p := pass{Unread: !ok, USD: usd}
	shown := len(l.Findings)
	for i := range found {
		p.count(l.add(&found[i], shown))
	}
	l.Passes = append(l.Passes, p)
	spent := 0.0
	for _, one := range l.Passes {
		spent += one.USD
	}
	if l.Measure || !p.Unread && !p.Lost && p.New+p.Changed == 0 || len(l.Passes) >= maxPasses || spent >= maxPassesUSD {
		l.Asked = true
		return verdictPrompt(l)
	}
	return passPrompt(l, p)
}

// notice sees a verdict that the hub took: after it nothing is asked. One that came
// before the reviewer was asked for it is refused there and changes nothing here.
func (l *reviewPasses) notice(e *agent.Event) error {
	if l == nil || e.Kind != agent.EventToolResult || e.Tool == nil || e.Tool.IsError {
		return nil
	}
	var call struct {
		Item struct {
			Tool   string `json:"tool"`
			Result *struct {
				IsError bool `json:"isError"`
			} `json:"result"`
		} `json:"item"`
	}
	if json.Unmarshal(e.Tool.Input, &call) == nil && call.Item.Tool == "review_task" && (call.Item.Result == nil || !call.Item.Result.IsError) {
		l.Posted = true
		return l.save()
	}
	return nil
}

// cut is what to ask after a turn that failed, for example on a limit: the findings of
// the passes before are worth one try for the verdict.
func (l *reviewPasses) cut(usd float64) string {
	if l.Asked || l.Posted || len(l.Findings) == 0 {
		return ""
	}
	l.Passes = append(l.Passes, pass{Unread: true, USD: usd})
	l.Asked = true
	return verdictPrompt(l)
}

// nextPass sends what the review asks next, "" = nothing. why says that it could not.
func (p *keeperPool) nextPass(ctx context.Context, f *followed, s agent.Session, l *reviewPasses, text string) (more bool, why string) {
	p.warnPasses(f.run, l.save())
	if text == "" {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(ctx, startFor)
	defer cancel()
	if err := p.hostOf(f.run).Send(ctx, f.id, text); err != nil {
		p.log.Warn("send the next pass of a review", zap.String("run", f.run), zap.Error(err))
		return false, "the reviewer could not be asked for its next pass"
	}
	if f.isStopping() { // the stop may have come before the message, which then began a turn
		if err := s.Stop(ctx); err != nil {
			p.log.Warn("stop the review again", zap.String("run", f.run), zap.Error(err))
		}
	}
	return true, ""
}

func (p *keeperPool) warnPasses(run string, err error) {
	if err != nil {
		p.log.Warn("a restart of the runner would forget this pass", zap.String("run", run), zap.Error(err))
	}
}
