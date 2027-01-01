package runnercli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SetUploadPoll sets how often the client asks whether an uploaded file was
// accepted (1 s by default). Call it before the first upload.
func (c *Client) SetUploadPoll(every time.Duration) { c.uploadPoll = every }

func (c *Client) attachDirect(ctx context.Context, path, name string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var grant struct {
		PutURL      string `json:"put_url"`
		CompleteURL string `json:"complete_url"`
		StatusURL   string `json:"status_url"`
	}
	meta := struct {
		Name string `json:"name"`
		Size int    `json:"size"`
	}{Name: name, Size: len(data)}
	if err := c.post(ctx, path+"/prepare", meta, &grant); err != nil {
		return err
	}
	target, err := url.Parse(grant.PutURL)
	if err != nil || target.Scheme != "https" || target.Host == "" || target.User != nil {
		return errors.New("invalid direct upload address")
	}
	if !uploadStatusPath(grant.CompleteURL, "/complete") || !uploadStatusPath(grant.StatusURL, "/status") {
		return errors.New("invalid upload status address")
	}
	// Never send the runner token or follow redirects on a capability URL.
	transport := &http.Client{Transport: c.http.Transport, Timeout: c.http.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if err := requestUpload(ctx, transport, http.MethodPut, grant.PutURL, bytes.NewReader(data), nil); err != nil {
		return fmt.Errorf("upload to object store: %w", err)
	}
	var status struct {
		State string `json:"state"`
		Error string `json:"error"`
	}
	if err := requestUpload(ctx, transport, http.MethodPost, c.hub+grant.CompleteURL, nil, &status); err != nil {
		return err
	}
	for status.State == "pending" {
		timer := time.NewTimer(cmp.Or(c.uploadPoll, time.Second))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if err := requestUpload(ctx, transport, http.MethodGet, c.hub+grant.StatusURL, nil, &status); err != nil {
			return err
		}
	}
	if status.State == "ready" {
		return nil
	}
	if status.Error != "" {
		return errors.New(status.Error)
	}
	return errors.New("attachment verification did not finish")
}

func uploadStatusPath(path, suffix string) bool {
	token, ok := strings.CutPrefix(path, "/uploads/")
	token, end := strings.CutSuffix(token, suffix)
	return ok && end && token != "" && !strings.ContainsAny(token, "/?#")
}

func requestUpload(ctx context.Context, transport *http.Client, method, address string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return errors.New("invalid upload request")
	}
	res, err := transport.Do(req)
	if err != nil {
		// The URL can contain a confidential write or read capability.
		return errors.New("upload request failed")
	}
	defer res.Body.Close() //nolint:errcheck // read-only response
	if res.StatusCode >= 300 {
		return fmt.Errorf("upload request answered %d", res.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(out); err != nil {
			return errors.New("invalid upload response")
		}
	}
	return nil
}
