// Package embedding turns task text into vectors for semantic search
// (HERO-104). It talks to OpenAI-compatible /v1/embeddings endpoints (Ollama,
// TEI and vLLM all serve one), keeps vectors in Mongo, and fills them through
// a background queue so a request never waits for a slow model.
package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// Endpoint is one embeddings server.
type Endpoint struct {
	Name    string        // "gpu-box", "cpu": shows up in logs
	URL     string        // base URL, e.g. http://127.0.0.1:11434
	Token   string        // optional bearer token
	Timeout time.Duration // per request; a busy gpu-box must not stall the queue
}

// Client embeds through the first endpoint that answers. The order is the
// owner's rule: gpu-box first, the prod CPU when gpu-box is down or busy. Every
// endpoint must serve the same model, so their vectors are comparable.
type Client struct {
	endpoints []Endpoint
	model     string
	http      *http.Client
	log       *zap.Logger
}

// NewClient builds a client; endpoints with an empty URL are skipped, so an
// unset EMBED_PRIMARY_URL just means "CPU only".
func NewClient(model string, log *zap.Logger, endpoints ...Endpoint) (*Client, error) {
	c := &Client{model: model, http: &http.Client{}, log: log}
	for _, e := range endpoints {
		if e.URL != "" {
			c.endpoints = append(c.endpoints, e)
		}
	}
	if model == "" || len(c.endpoints) == 0 || log == nil {
		return nil, fmt.Errorf("embedding: model, at least one endpoint URL and a logger are required")
	}
	return c, nil
}

// Model is the model name; stored with each vector so a model change is a
// re-embed, not a silent mix of incompatible vectors.
func (c *Client) Model() string { return c.model }

type embedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// Embed returns one vector per text, in order. It tries each endpoint in turn
// and returns the last error when none answered.
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	var lastErr error
	for _, e := range c.endpoints {
		vecs, err := c.embedAt(ctx, e, texts)
		if err == nil {
			return vecs, nil
		}
		lastErr = err
		logctx.L(ctx, c.log).Debug("embedding endpoint failed, trying the next", zap.String("endpoint", e.Name), zap.Error(err))
	}
	return nil, fmt.Errorf("embedding: no endpoint answered: %w", lastErr)
}

func (c *Client) embedAt(ctx context.Context, e Endpoint, texts []string) ([][]float32, error) {
	timeout := e.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := json.Marshal(embedRequest{Model: c.model, Input: texts})
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(e.URL, "/")+"/v1/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if e.Token != "" {
		req.Header.Set("Authorization", "Bearer "+e.Token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.Name, err)
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			logctx.L(ctx, c.log).Debug("close embeddings body", zap.Error(cerr))
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", e.Name, resp.StatusCode)
	}
	var out embedResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("%s: decode: %w", e.Name, err)
	}
	if len(out.Data) != len(texts) {
		return nil, fmt.Errorf("%s: got %d vectors for %d texts", e.Name, len(out.Data), len(texts))
	}
	vecs := make([][]float32, len(texts))
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(vecs) || len(d.Embedding) == 0 {
			return nil, fmt.Errorf("%s: bad vector at index %d", e.Name, d.Index)
		}
		vecs[d.Index] = d.Embedding
	}
	return vecs, nil
}
