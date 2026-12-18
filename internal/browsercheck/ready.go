package browsercheck

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// WaitReady polls base+path until it answers below 500 or wait runs out.
// The app under test starts next to the browser and nobody knows how long
// its start takes, so the check waits for it instead of the runner.
func WaitReady(ctx context.Context, base, path string, wait time.Duration) error {
	url := strings.TrimRight(base, "/") + path
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	client := &http.Client{Timeout: 5 * time.Second}
	var last string
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				return nil
			}
			last = resp.Status
		} else {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the app did not answer %s within %s (last: %s)", url, wait, last)
		case <-time.After(time.Second):
		}
	}
}
