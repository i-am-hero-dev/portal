package sessionrelay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// hubInfo is what the hub says of itself.
type hubInfo struct {
	Data struct {
		Commit string `json:"gitCommit"`
	} `json:"data"`
	at time.Time // the hub's time, zero from an older hub
}

func (h *Hub) info(ctx context.Context) (*hubInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.BaseURL+"/version", http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build /version: %w", err)
	}
	resp, err := h.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get /version: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read-only body
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get /version: status %d", resp.StatusCode)
	}
	var out hubInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode /version: %w", err)
	}
	out.at = h.heard(resp)
	return &out, nil
}

// Build is the commit the hub was built from.
func (h *Hub) Build(ctx context.Context) (string, error) {
	in, err := h.info(ctx)
	if err != nil {
		return "", err
	}
	return in.Data.Commit, nil
}

// Time asks the hub for its time; zero from an older hub.
func (h *Hub) Time(ctx context.Context) (time.Time, error) {
	in, err := h.info(ctx)
	if err != nil {
		return time.Time{}, err
	}
	return in.at, nil
}
