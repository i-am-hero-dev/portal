package sessionrelay

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"iamhero.dev/pkg/utc"
)

// What the relay reads from a thread's history: the answer of a turn that
// ended while nobody listened, and the turn of a message whose write was not
// confirmed. Only parameters of the daemon's stable API may be used: it
// refuses the experimental ones.

// A turn is looked for among the thread's newest turnPages*turnPage ones, a
// message in a turn among its newest itemPages*itemPage items.
const (
	turnPage  = 10
	turnPages = 10
	itemPage  = 50
	itemPages = 20
)

// unsureFor is how long a message whose write was not confirmed is looked for
// in a thread that is idle. A busy daemon can take it later than we waited.
const unsureFor = 10 * time.Minute

// errNotTaken: the history does not have the message now, it may still come.
var errNotTaken = errors.New("codex has not taken the message so far")

// historyTurn is a turn as the summary view shows it: its first prompt and its
// final answer, no tool output and no message that joined it later.
type historyTurn struct {
	ID     string      `json:"id"`
	Status string      `json:"status"`
	Items  []agentItem `json:"items"`
}

// asks: the item is the prompt that carried the message. The marker is the end
// of such a prompt; elsewhere it is a quote.
func (it agentItem) asks(msgID string) bool {
	if it.Type != "userMessage" {
		return false
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(it.Content, &parts) != nil {
		return false
	}
	var text strings.Builder
	for _, part := range parts {
		text.WriteString(part.Text)
	}
	return strings.HasSuffix(strings.TrimSpace(text.String()), "("+MarkerPrefix+msgID+")")
}

// pages calls the list method until visit says that it found what it wants.
func pages[T any](ctx context.Context, c *codexConn, method string, params map[string]any, most int, visit func(T) bool) error {
	for range most {
		var page struct {
			Data       []T    `json:"data"`
			NextCursor string `json:"nextCursor"`
		}
		if err := c.Call(ctx, method, params, &page); err != nil {
			return err
		}
		for _, v := range page.Data {
			if visit(v) {
				return nil
			}
		}
		if page.NextCursor == "" {
			break
		}
		params["cursor"] = page.NextCursor
	}
	return errTurnGone
}

// findTurn returns the first turn, from the newest, that fits.
func findTurn(ctx context.Context, c *codexConn, threadID string, fits func(historyTurn) bool) (found historyTurn, err error) {
	params := map[string]any{keyThreadID: threadID, "limit": turnPage, "itemsView": "summary"}
	err = pages(ctx, c, "thread/turns/list", params, turnPages, func(t historyTurn) bool {
		found = t
		return fits(t)
	})
	return found, err
}

// storedAnswer reads the final answer of a turn; over is false while the turn
// runs.
func storedAnswer(ctx context.Context, c *codexConn, threadID, turnID string) (text string, over bool, err error) {
	t, err := findTurn(ctx, c, threadID, func(t historyTurn) bool { return t.ID == turnID })
	if err != nil {
		return "", false, err
	}
	for _, it := range t.Items {
		if it.final() {
			text = strings.TrimSpace(it.Text)
		}
	}
	return text, t.Status != "inProgress", nil
}

// turnOfMessage finds the turn that took a message whose write was not
// confirmed: errNotTaken while it may still come, errTurnGone when it never did.
func turnOfMessage(ctx context.Context, c *codexConn, t CodexThread, a awaitedMsg) (string, error) {
	turn, err := a.Turn, error(nil)
	if turn == "" {
		var found historyTurn
		found, err = findTurn(ctx, c, t.ID, func(h historyTurn) bool {
			for _, it := range h.Items {
				if it.asks(a.id) {
					return true
				}
			}
			return false
		})
		turn = found.ID
	} else {
		// It was to join this running turn: the summary does not show that.
		params := map[string]any{keyThreadID: t.ID, "turnId": turn, "limit": itemPage, "sortDirection": "desc"}
		type entry struct {
			Item agentItem `json:"item"`
		}
		err = pages(ctx, c, "thread/items/list", params, itemPages, func(e entry) bool { return e.Item.asks(a.id) })
	}
	if errors.Is(err, errTurnGone) && (t.Active || utc.Now().Sub(a.Since) < unsureFor) {
		return "", errNotTaken
	}
	return turn, err
}
