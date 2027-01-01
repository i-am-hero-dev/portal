package hookcli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// maxToolAnswer bounds what is read of the hub's answer.
const maxToolAnswer = 1 << 20

var errToolRefused = errors.New("iamhero refused the call")

// callTool calls an MCP tool of the hub and reads its structured answer into out.
func callTool(ctx context.Context, cfg Config, name string, args map[string]any, out any) error {
	if cfg.Token == "" {
		return errors.New("no token, run the iamhero-setup skill")
	}
	body, err := marshalNoEscape(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	if err != nil {
		return err
	}
	resp, err := postResponse(ctx, cfg, "/mcp", body, false, http.Header{"Accept": {"application/json, text/event-stream"}})
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("no answer in time")
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }() // read to the limit below
	if resp.StatusCode != http.StatusOK {
		return &statusError{code: resp.StatusCode}
	}
	var answer struct {
		Result *struct {
			IsError bool            `json:"isError"`
			Data    json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, maxToolAnswer)).Decode(&answer); err != nil {
		return errors.New("its answer could not be read")
	}
	if answer.Result == nil || answer.Result.IsError || len(answer.Result.Data) == 0 {
		return errToolRefused
	}
	if json.Unmarshal(answer.Result.Data, out) != nil {
		return errors.New("its answer could not be read")
	}
	return nil
}
